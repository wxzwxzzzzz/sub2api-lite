package service

import "time"

type codexObservedWindow struct {
	used  float64
	reset time.Time
}

type codexObservedWindows struct {
	at         time.Time
	five, week codexObservedWindow
}

// Keep partial headers independent. A new window or an explicit transition
// through 100% must reach the scheduler even between ordinary samples.
func (w *codexObservedWindow) observe(at time.Time, used *float64, seconds *int) bool {
	urgent := false
	if used != nil {
		urgent = (*used >= 100) != (w.used >= 100) || (*used == 0 && w.used > 0)
		w.used = *used
	}
	if seconds != nil {
		reset := at.Add(time.Duration(max(0, *seconds)) * time.Second)
		// A later partial header can supply the missing deadline for a full window.
		if w.reset.IsZero() {
			urgent = urgent || w.used >= 100
		} else if used != nil && !at.Before(w.reset) && reset.After(w.reset) {
			urgent = true
		}
		w.reset = reset
	}
	return urgent
}

func (t *accountWriteThrottle) observeCodex(id int64, now time.Time, snapshot *OpenAICodexUsageSnapshot) bool {
	at := codexSnapshotBaseTime(snapshot, now)
	limits := snapshot.Normalize()
	if t == nil || id <= 0 || limits == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.windows == nil {
		t.windows = make(map[int64]codexObservedWindows)
	}
	w := t.windows[id]
	if at.Before(w.at) {
		return false
	}
	w.at = at
	five := w.five.observe(at, limits.Used5hPercent, limits.Reset5hSeconds)
	week := w.week.observe(at, limits.Used7dPercent, limits.Reset7dSeconds)
	t.windows[id] = w
	urgent := five || week
	if last, ok := t.lastByID[id]; !urgent && ok && now.Sub(last) < t.minInterval {
		return false
	}
	if t.lastByID == nil {
		t.lastByID = make(map[int64]time.Time)
	}
	t.lastByID[id] = now
	if len(t.windows) > 4096 {
		for key, old := range t.windows {
			if now.Sub(old.at) > time.Hour {
				delete(t.windows, key)
				delete(t.lastByID, key)
			}
		}
	}
	return true
}

func (t *accountWriteThrottle) retryCodex(id int64, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lastByID[id].Equal(now) {
		delete(t.lastByID, id)
	}
}
