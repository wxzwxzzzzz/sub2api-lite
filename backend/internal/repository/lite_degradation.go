package repository

import (
	"context"
	_ "embed"
	"encoding/json"
	"time"
)

//go:embed lite_degradation.sql
var degradationHistorySQL string

func (r *personalRepository) DegradationHistory(ctx context.Context, start, end time.Time, account, merchant, batch int64) (json.RawMessage, error) {
	var data json.RawMessage
	err := r.db.QueryRowContext(ctx, degradationHistorySQL, start, end, account, merchant, batch).Scan(&data)
	return data, err
}
