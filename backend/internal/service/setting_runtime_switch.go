package service

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
)

const (
	settingKeyVideoRead       = "codex_video_read_bridge_enabled"
	settingKeySubagentRouting = "codex_subagent_routing_enabled"
)

// Lite shares one SettingService between the console and the gateway. Only the
// first read needs the database. Serialize it with saves to avoid stale writes.
type runtimeSwitch struct {
	mu    sync.Mutex
	value atomic.Pointer[bool]
}

func (sw *runtimeSwitch) load(ctx context.Context, repo SettingRepository, key string, fallback bool) (bool, error) {
	if v := sw.value.Load(); v != nil {
		return *v, nil
	}
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if v := sw.value.Load(); v != nil {
		return *v, nil
	}
	raw, err := repo.GetValue(ctx, key)
	var enabled bool
	switch {
	case errors.Is(err, ErrSettingNotFound):
		enabled = fallback
	case err != nil:
		return false, err
	default:
		enabled, err = strconv.ParseBool(raw)
		if err != nil {
			return false, err
		}
	}
	sw.value.Store(&enabled)
	return enabled, nil
}

func (sw *runtimeSwitch) save(ctx context.Context, repo SettingRepository, key string, enabled bool) error {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if err := repo.Set(ctx, key, strconv.FormatBool(enabled)); err != nil {
		return err
	}
	sw.value.Store(&enabled)
	return nil
}

func (s *SettingService) VideoReadEnabled(ctx context.Context) (bool, error) {
	return s.videoRead.load(ctx, s.settingRepo, settingKeyVideoRead, s.cfg == nil || s.cfg.Gateway.CodexVideoReadBridgeEnabled)
}

func (s *SettingService) SetVideoReadEnabled(ctx context.Context, enabled bool) error {
	return s.videoRead.save(ctx, s.settingRepo, settingKeyVideoRead, enabled)
}

func (s *SettingService) SubagentRoutingEnabled(ctx context.Context) (bool, error) {
	return s.subagentRouting.load(ctx, s.settingRepo, settingKeySubagentRouting, false)
}

func (s *SettingService) SetSubagentRoutingEnabled(ctx context.Context, enabled bool) error {
	return s.subagentRouting.save(ctx, s.settingRepo, settingKeySubagentRouting, enabled)
}
