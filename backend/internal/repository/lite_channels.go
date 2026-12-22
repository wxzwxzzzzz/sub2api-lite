package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const channelSource = ` FROM api_keys k JOIN groups g ON g.id=k.group_id
	WHERE k.user_id=$1 AND k.deleted_at IS NULL AND g.deleted_at IS NULL AND g.platform='openai'`

func (r *personalRepository) ListChannels(ctx context.Context, ownerID int64) (*service.LiteChannelList, error) {
	result := &service.LiteChannelList{Items: []service.LiteChannel{}, Accounts: []service.LiteChannelAccount{}}
	rows, err := r.db.QueryContext(ctx, `SELECT g.id,g.name,g.name=$2,k.status='active',g.lite_channel_revision,
		g.lite_all_accounts OR g.name=$2, g.allow_image_generation,g.force_openai_fast,g.force_openai_ultrafast,
		'sk-••••••••••••' || right(k.key,4), k.last_used_at,
		ARRAY(SELECT ag.account_id FROM account_groups ag JOIN accounts a ON a.id=ag.account_id
			WHERE ag.group_id=g.id AND a.deleted_at IS NULL AND a.platform='openai' ORDER BY ag.account_id),
		ARRAY(SELECT jsonb_array_elements_text(g.model_allowlist->'models') WHERE g.model_allowlist->>'enabled'='true')`+
		channelSource+` ORDER BY g.name=$2 DESC, g.id`, ownerID, service.PersonalGroupName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ch service.LiteChannel
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.Default, &ch.Enabled, &ch.Revision,
			&ch.AllAccounts, &ch.AllowImageGeneration, &ch.ForceFast, &ch.ForceUltrafast,
			&ch.MaskedKey, &ch.LastUsedAt, pq.Array(&ch.AccountIDs), pq.Array(&ch.Models)); err != nil {
			return nil, err
		}
		result.Items = append(result.Items, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	accounts, err := r.db.QueryContext(ctx, `SELECT id,name,type,status,schedulable AND `+scheduleOpenSQL("extra")+` FROM accounts
		WHERE platform='openai' AND deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer accounts.Close()
	for accounts.Next() {
		var a service.LiteChannelAccount
		if err := accounts.Scan(&a.ID, &a.Name, &a.Type, &a.Status, &a.Schedulable); err != nil {
			return nil, err
		}
		result.Accounts = append(result.Accounts, a)
	}
	return result, accounts.Err()
}

func (r *personalRepository) ChannelKey(ctx context.Context, ownerID, id int64) (string, error) {
	var key string
	err := r.db.QueryRowContext(ctx, `SELECT k.key`+channelSource+` AND g.id=$2`, ownerID, id).Scan(&key)
	return key, translatePersistenceError(err, service.ErrLiteChannelMissing, nil)
}

// Serialize edits, rotation and retirement for one channel. Never lock another
// channel's key, even when its membership overlaps this one.
func lockChannel(ctx context.Context, tx *sql.Tx, ownerID, id, revision int64) (string, bool, error) {
	var key string
	var primary bool
	var current int64
	err := tx.QueryRowContext(ctx, `SELECT k.key,g.name=$3,g.lite_channel_revision`+channelSource+
		` AND g.id=$2 FOR NO KEY UPDATE OF k,g`, ownerID, id, service.PersonalGroupName).Scan(&key, &primary, &current)
	if err != nil {
		return "", false, translatePersistenceError(err, service.ErrLiteChannelMissing, nil)
	}
	if current != revision {
		return "", false, service.ErrLiteChannelChanged
	}
	return key, primary, nil
}

func (r *personalRepository) SaveChannel(ctx context.Context, ownerID, id int64, input service.LiteChannelConfig, newKey string) (int64, string, error) {
	if err := input.Normalize(); err != nil {
		return 0, "", err
	}
	allowlist, err := json.Marshal(service.GroupModelAllowlist{Enabled: len(input.Models) > 0, Models: input.Models})
	if err != nil {
		return 0, "", err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = tx.Rollback() }()
	status := service.StatusDisabled
	if input.Enabled {
		status = service.StatusActive
	}
	var key string
	var primary bool
	if id == 0 {
		if input.Name == service.PersonalGroupName || newKey == "" {
			return 0, "", service.ErrLiteChannelName
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO groups (name,platform,subscription_type,lite_all_accounts,
			model_allowlist,allow_image_generation,force_openai_fast,force_openai_ultrafast,free_openai_fast)
			SELECT $1,'openai','standard',$2,$3::jsonb,$4,$5,$6,free_openai_fast FROM groups
			WHERE name=$7 AND deleted_at IS NULL RETURNING id`, input.Name, input.AllAccounts, string(allowlist),
			input.AllowImageGeneration, input.ForceFast, input.ForceUltrafast, service.PersonalGroupName).Scan(&id)
		if err != nil {
			return 0, "", translatePersistenceError(err, service.ErrLiteChannelMissing, service.ErrLiteChannelName)
		}
		key = newKey
		_, err = tx.ExecContext(ctx, `INSERT INTO api_keys (user_id,group_id,key,name,status) VALUES ($1,$2,$3,$4,$5)`,
			ownerID, id, key, input.Name, status)
	} else {
		key, primary, err = lockChannel(ctx, tx, ownerID, id, input.Revision)
		if err != nil {
			return 0, "", err
		}
		if primary && (input.Name != service.PersonalGroupName || !input.AllAccounts) {
			return 0, "", service.ErrLiteChannelDefault
		}
		_, err = tx.ExecContext(ctx, `UPDATE groups SET name=$2,lite_all_accounts=$3,model_allowlist=$4::jsonb,
			allow_image_generation=$5,force_openai_fast=$6,force_openai_ultrafast=$7,
			lite_channel_revision=lite_channel_revision+1,updated_at=now() WHERE id=$1`, id, input.Name,
			input.AllAccounts && !primary, string(allowlist), input.AllowImageGeneration, input.ForceFast, input.ForceUltrafast)
		if err != nil {
			return 0, "", translatePersistenceError(err, nil, service.ErrLiteChannelName)
		}
		_, err = tx.ExecContext(ctx, `UPDATE api_keys SET name=$2,status=$3,updated_at=now()
			WHERE group_id=$1 AND deleted_at IS NULL`, id, input.Name, status)
	}
	if err != nil {
		return 0, "", err
	}
	var changed []int64
	if !primary {
		changed, err = replaceChannelAccounts(ctx, tx, id, input.AllAccounts, input.AccountIDs)
		if err != nil {
			return 0, "", err
		}
	}
	return id, key, r.commitChannel(ctx, tx, id, changed)
}

func replaceChannelAccounts(ctx context.Context, tx *sql.Tx, id int64, all bool, ids []int64) ([]int64, error) {
	// Account imports may be adding default links while a channel switches to
	// or from all accounts. Take the membership snapshot after those writes.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE account_groups IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return nil, err
	}
	var selected []int64
	err := tx.QueryRowContext(ctx, `SELECT ARRAY(SELECT id FROM accounts WHERE platform='openai'
		AND deleted_at IS NULL AND ($1 OR id=ANY($2)) ORDER BY id)`, all, pq.Array(ids)).Scan(pq.Array(&selected))
	if err != nil {
		return nil, err
	}
	if !all && len(selected) != len(ids) {
		return nil, service.ErrLiteChannelAccounts
	}
	var changed []int64
	err = tx.QueryRowContext(ctx, `WITH removed AS (
		DELETE FROM account_groups WHERE group_id=$1 AND NOT (account_id=ANY($2::bigint[])) RETURNING account_id
	), added AS (
		INSERT INTO account_groups (account_id,group_id) SELECT unnest($2::bigint[]),$1
		ON CONFLICT DO NOTHING RETURNING account_id
	) SELECT ARRAY(SELECT account_id FROM removed UNION ALL SELECT account_id FROM added)`,
		id, pq.Array(selected)).Scan(pq.Array(&changed))
	return changed, err
}

func (r *personalRepository) ResetChannelKey(ctx context.Context, ownerID, id, revision int64, newKey string) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	old, _, err := lockChannel(ctx, tx, ownerID, id, revision)
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE api_keys SET key=$2,updated_at=now() WHERE key=$1 AND deleted_at IS NULL`, old, newKey); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE groups SET lite_channel_revision=lite_channel_revision+1 WHERE id=$1`, id); err != nil {
		return "", err
	}
	return old, tx.Commit()
}

func (r *personalRepository) DeleteChannel(ctx context.Context, ownerID, id, revision int64) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	key, primary, err := lockChannel(ctx, tx, ownerID, id, revision)
	if err != nil {
		return "", err
	}
	if primary {
		return "", service.ErrLiteChannelDefault
	}
	if _, err = tx.ExecContext(ctx, `UPDATE api_keys SET deleted_at=now(),updated_at=now(),status='disabled' WHERE key=$1`, key); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE groups SET deleted_at=now(),updated_at=now(),status='disabled' WHERE id=$1`, id); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM settings WHERE key=$1`, service.LiteSchedulingKey(id)); err != nil {
		return "", err
	}
	changed, err := replaceChannelAccounts(ctx, tx, id, false, []int64{})
	if err != nil {
		return "", err
	}
	return key, r.commitChannel(ctx, tx, id, changed)
}

func (r *personalRepository) commitChannel(ctx context.Context, tx *sql.Tx, id int64, changed []int64) error {
	if err := enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventGroupChanged, nil, &id, nil); err != nil {
		return err
	}
	if len(changed) > 0 {
		payload := map[string]any{"account_ids": changed, "group_ids": []int64{id}}
		if err := enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountBulkChanged, nil, nil, payload); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	r.accounts.syncSchedulerAccountSnapshots(syncCtx, changed)
	return nil
}
