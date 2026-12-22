package repository

import (
	"context"
	"database/sql"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type personalRepository struct {
	db       *sql.DB
	accounts *accountRepository
}

func NewPersonalRepository(client *dbent.Client, db *sql.DB, cache service.SchedulerCache) service.PersonalRepository {
	return &personalRepository{db: db, accounts: newAccountRepositoryWithSQL(client, db, cache)}
}

func (r *personalRepository) Key(ctx context.Context, ownerID int64) (string, error) {
	var key string
	err := r.db.QueryRowContext(ctx, `SELECT k.key FROM api_keys k JOIN groups g ON g.id=k.group_id
		WHERE k.user_id=$1 AND k.deleted_at IS NULL AND g.name=$2 AND g.deleted_at IS NULL`, ownerID, service.PersonalGroupName).Scan(&key)
	return key, err
}

// Compare and swap so overlapping resets cannot invalidate each other's result.
func (r *personalRepository) ReplaceKey(ctx context.Context, ownerID int64, old, next string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `WITH current_channel AS (
		SELECT k.id, g.id AS group_id FROM api_keys k JOIN groups g ON g.id=k.group_id
		WHERE g.name=$4 AND g.deleted_at IS NULL AND k.user_id=$2 AND k.key=$3 AND k.deleted_at IS NULL
		FOR NO KEY UPDATE OF k,g
	), changed AS (
		UPDATE api_keys k SET key=$1, updated_at=now() FROM current_channel ch
		WHERE ch.id=k.id RETURNING ch.group_id
	) UPDATE groups SET lite_channel_revision=lite_channel_revision+1 WHERE id IN (SELECT group_id FROM changed)`,
		next, ownerID, old, service.PersonalGroupName)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	return count == 1, err
}

func (r *personalRepository) Proxy(ctx context.Context) (string, int, error) {
	var host string
	var port int
	err := r.db.QueryRowContext(ctx, `SELECT host, port FROM proxies WHERE lite_global AND status='active' AND deleted_at IS NULL`).Scan(&host, &port)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return host, port, err
}

func (r *personalRepository) SaveProxy(ctx context.Context, host string, port int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize against account imports and independent proxy assignments.
	if _, err = tx.ExecContext(ctx, "LOCK TABLE accounts IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	if host == "" {
		_, err = tx.ExecContext(ctx, "UPDATE proxies SET deleted_at=now(), updated_at=now() WHERE lite_global AND deleted_at IS NULL")
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO proxies (name, protocol, host, port, status, created_at, updated_at, lite_global)
			VALUES ('HTTP', 'http', $1, $2, 'active', now(), now(), true)
			ON CONFLICT ((1)) WHERE lite_global AND deleted_at IS NULL DO UPDATE SET
			host=$1, port=$2, protocol='http', status='active', expires_at=NULL, updated_at=now()`, host, port)
	}
	if err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `UPDATE accounts SET proxy_id=(
		SELECT id FROM proxies WHERE lite_global AND deleted_at IS NULL AND status='active'
	),updated_at=now() WHERE lite_proxy_choice=0 AND deleted_at IS NULL RETURNING id`)
	if err != nil {
		return err
	}
	return r.commitProxyAccounts(ctx, tx, rows, tx.Commit)
}
