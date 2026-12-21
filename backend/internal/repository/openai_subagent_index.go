package repository

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Keep only a bounded list of recent child keys. Account IDs are always read
// from the actual sticky bindings, so expiry and failover need no second write.
const maxIndexedCodexChildren = 512

func codexSubagentIndexKey(groupID int64, family string) string {
	return fmt.Sprintf("openai_subagents:%d:%s", groupID, family)
}

func (c *gatewayCache) RememberCodexSubagent(ctx context.Context, groupID int64, family, child string, ttl time.Duration) error {
	key := codexSubagentIndexKey(groupID, family)
	_, err := c.rdb.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.ZAdd(ctx, key, redis.Z{Score: float64(time.Now().UnixMilli()), Member: child})
		pipe.ZRemRangeByRank(ctx, key, 0, -maxIndexedCodexChildren-1)
		pipe.Expire(ctx, key, ttl)
		return nil
	})
	return err
}

func (c *gatewayCache) CodexSubagentAccounts(ctx context.Context, groupID int64, family, parent string) (int64, map[int64]int, error) {
	children, err := c.rdb.ZRange(ctx, codexSubagentIndexKey(groupID, family), -maxIndexedCodexChildren, -1).Result()
	if err != nil {
		return 0, nil, err
	}
	keys := make([]string, 1, 1+len(children))
	keys[0] = buildSessionKey(groupID, parent)
	for _, child := range children {
		keys = append(keys, buildSessionKey(groupID, child))
	}
	values, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return 0, nil, err
	}
	var parentID int64
	counts := make(map[int64]int)
	for i, value := range values {
		raw, _ := value.(string)
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if i == 0 {
			parentID = id
		} else {
			counts[id]++
		}
	}
	return parentID, counts, nil
}
