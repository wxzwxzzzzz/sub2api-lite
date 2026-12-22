package repository

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Lock the same channel and key as SaveChannel before testing generation.
// Two first writes race on the unique settings key, later writes compare the
// generation in the row being updated. A stale write affects zero rows.
func (r *settingRepository) SaveLiteScheduling(ctx context.Context, owner, id, revision int64, policy service.LiteSchedulingPolicy) error {
	expected := policy.Generation
	policy.Generation++
	data, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	const owned = `WITH owned AS (SELECT g.id` + channelSource +
		` AND g.id=$2 AND g.lite_channel_revision=$3 FOR NO KEY UPDATE OF k,g) `
	query := owned + `INSERT INTO settings(key,value,updated_at)
        SELECT $4,$5,now() FROM owned ON CONFLICT (key) DO NOTHING`
	args := []any{owner, id, revision, service.LiteSchedulingKey(id), string(data)}
	if expected != 0 {
		query = owned + `UPDATE settings SET value=$5, updated_at=now() FROM owned
            WHERE key=$4 AND (value::jsonb->>'generation')=$6`
		args = append(args, strconv.FormatInt(expected, 10))
	}
	result, err := r.client.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return service.ErrLiteChannelChanged
	}
	return nil
}
