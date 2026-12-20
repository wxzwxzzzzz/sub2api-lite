package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const AccountScheduleKey = "account_schedule"

var (
	accountScheduleZone = time.FixedZone("UTC+8", 8*60*60)
	accountScheduleDays = map[string]time.Weekday{
		"mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday, "thu": time.Thursday,
		"fri": time.Friday, "sat": time.Saturday, "sun": time.Sunday,
	}
	errAccountSchedule = infraerrors.BadRequest("INVALID_ACCOUNT_SCHEDULE", "请选择重复日期，并填写不同的开启和关闭时间（HH:mm）")
)

type accountSchedule struct {
	enabled bool
	days    [7]bool
	start   int
	end     int
}

func scheduleMinute(value any) (int, bool) {
	text, ok := value.(string)
	if !ok || len(text) != 5 {
		return 0, false
	}
	clock, err := time.Parse("15:04", text)
	return clock.Hour()*60 + clock.Minute(), err == nil
}

// Decode the JSONB/Redis representation directly, without serializing the account on each selection.
func parseAccountSchedule(value any) (accountSchedule, error) {
	var schedule accountSchedule
	if value == nil {
		return schedule, nil
	}
	fields, ok := value.(map[string]any)
	if !ok || len(fields) != 4 {
		return schedule, errAccountSchedule
	}
	enabled, validEnabled := fields["enabled"].(bool)
	start, validStart := scheduleMinute(fields["start"])
	end, validEnd := scheduleMinute(fields["end"])
	days, validDays := fields["days"].([]any)
	if !validEnabled || !validStart || !validEnd || start == end || !validDays || len(days) == 0 || len(days) > 7 {
		return schedule, errAccountSchedule
	}
	schedule.enabled, schedule.start, schedule.end = enabled, start, end
	for _, raw := range days {
		name, _ := raw.(string)
		day, valid := accountScheduleDays[name]
		if !valid || schedule.days[day] {
			return schedule, errAccountSchedule
		}
		schedule.days[day] = true
	}
	return schedule, nil
}

// Evaluate on admission, including cached and sticky accounts. The manual switch and
// automated holds keep their own state across time boundaries and process restarts.
func (a *Account) SchedulePausedAt(now time.Time) bool {
	if a == nil || a.Extra[AccountScheduleKey] == nil {
		return false
	}
	schedule, err := parseAccountSchedule(a.Extra[AccountScheduleKey])
	if err != nil {
		return true
	}
	if !schedule.enabled {
		return false
	}
	local := now.In(accountScheduleZone)
	minute := local.Hour()*60 + local.Minute()
	day := local.Weekday()
	if schedule.start < schedule.end {
		return !schedule.days[day] || minute < schedule.start || minute >= schedule.end
	}
	// An overnight interval belongs to the day on which it started.
	if minute < schedule.end {
		return !schedule.days[(day+6)%7]
	}
	return minute < schedule.start || !schedule.days[day]
}

// Queued requests and later WebSocket turns may outlive the original selection
// or a change of schedule. A failed cache read still honors the selected rule.
func (s *OpenAIGatewayService) SchedulePausedAfterWait(ctx context.Context, account *Account) bool {
	if account == nil {
		return false
	}
	if s != nil && s.schedulerSnapshot != nil {
		latest, err := s.schedulerSnapshot.GetAccount(ctx, account.ID)
		if err == nil && latest != nil && !latest.UpdatedAt.Before(account.UpdatedAt) {
			account = latest
		}
	}
	if account.SchedulePausedAt(time.Now()) {
		return true
	}
	return account.IsCredentialShadow() && s != nil && !parentHealthyForShadow(account, s.parentAccountLookup(ctx))
}
