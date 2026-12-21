package service

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrLiteChannelMissing  = infraerrors.NotFound("CHANNEL_NOT_FOUND", "渠道不存在")
	ErrLiteChannelChanged  = infraerrors.Conflict("CHANNEL_CHANGED", "渠道已变更，请刷新后重试")
	ErrLiteChannelName     = infraerrors.Conflict("CHANNEL_NAME_EXISTS", "渠道名称已被使用")
	ErrLiteChannelDefault  = infraerrors.BadRequest("DEFAULT_CHANNEL", "默认渠道保留 OpenAI 名称和全部账号，不能删除")
	ErrLiteChannelAccounts = infraerrors.BadRequest("CHANNEL_ACCOUNTS", "请选择有效的 OpenAI 账号，或使用全部账号")
)

type LiteChannelConfig struct {
	Name                 string   `json:"name"`
	Enabled              bool     `json:"enabled"`
	AllAccounts          bool     `json:"all_accounts"`
	AccountIDs           []int64  `json:"account_ids"`
	Models               []string `json:"models"`
	AllowImageGeneration bool     `json:"allow_image_generation"`
	ForceFast            bool     `json:"force_openai_fast"`
	ForceUltrafast       bool     `json:"force_openai_ultrafast"`
	Revision             int64    `json:"revision"`
}

type LiteChannel struct {
	Observation *PoolObservationConfig `json:"observation,omitempty"`
	LiteChannelConfig
	ID         int64      `json:"id"`
	Default    bool       `json:"is_default"`
	MaskedKey  string     `json:"masked_key"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type LiteChannelAccount struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Schedulable bool   `json:"schedulable"`
}

type LiteChannelList struct {
	Items    []LiteChannel        `json:"items"`
	Accounts []LiteChannelAccount `json:"accounts"`
}

// Keys returned by mutations are used only for invalidating cached credentials.
type LiteChannelRepository interface {
	ListChannels(ctx context.Context, ownerID int64) (*LiteChannelList, error)
	ChannelKey(ctx context.Context, ownerID, id int64) (string, error)
	SaveChannel(ctx context.Context, ownerID, id int64, input LiteChannelConfig, newKey string) (int64, string, error)
	ResetChannelKey(ctx context.Context, ownerID, id, revision int64, newKey string) (string, error)
	DeleteChannel(ctx context.Context, ownerID, id, revision int64) (string, error)
}

func (c *LiteChannelConfig) Normalize() error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || utf8.RuneCountInString(c.Name) > 100 || strings.IndexFunc(c.Name, unicode.IsControl) >= 0 {
		return infraerrors.BadRequest("CHANNEL_NAME", "请输入 1 至 100 个字符的渠道名称")
	}
	if c.AllAccounts {
		c.AccountIDs = nil
	} else {
		if len(c.AccountIDs) == 0 {
			return ErrLiteChannelAccounts
		}
		seen := make(map[int64]bool, len(c.AccountIDs))
		for _, id := range c.AccountIDs {
			if id <= 0 || seen[id] {
				return ErrLiteChannelAccounts
			}
			seen[id] = true
		}
	}
	for _, model := range c.Models {
		if len(model) > 256 || strings.IndexFunc(model, unicode.IsControl) >= 0 {
			return infraerrors.BadRequest("CHANNEL_MODEL", "模型名称过长或包含控制字符")
		}
	}
	list, err := normalizeGroupModelAllowlist(GroupModelAllowlist{Enabled: len(c.Models) > 0, Models: c.Models})
	if err != nil {
		return err
	}
	c.Models = list.Models
	return nil
}
