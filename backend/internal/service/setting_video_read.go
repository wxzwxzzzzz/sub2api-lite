package service

import (
	"context"
	"errors"
	"strconv"
)

const settingKeyVideoRead = "codex_video_read_bridge_enabled"

// The single Lite instance shares this SettingService between admin and
// gateway handlers. Only video requests need the setting. Serialize the first
// load with saves so a slow initial read cannot undo a later update.
func (s *SettingService) VideoReadEnabled(ctx context.Context) (bool, error) {
	s.videoReadMu.Lock()
	defer s.videoReadMu.Unlock()
	if s.videoReadEnabled != nil {
		return *s.videoReadEnabled, nil
	}
	raw, err := s.settingRepo.GetValue(ctx, settingKeyVideoRead)
	var enabled bool
	switch {
	case errors.Is(err, ErrSettingNotFound):
		enabled = s.cfg == nil || s.cfg.Gateway.CodexVideoReadBridgeEnabled
	case err != nil:
		return false, err
	default:
		enabled, err = strconv.ParseBool(raw)
		if err != nil {
			return false, err
		}
	}
	s.videoReadEnabled = &enabled
	return enabled, nil
}

func (s *SettingService) SetVideoReadEnabled(ctx context.Context, enabled bool) error {
	s.videoReadMu.Lock()
	defer s.videoReadMu.Unlock()
	if err := s.settingRepo.Set(ctx, settingKeyVideoRead, strconv.FormatBool(enabled)); err != nil {
		return err
	}
	s.videoReadEnabled = &enabled
	return nil
}
