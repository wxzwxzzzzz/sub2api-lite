package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *accountRepository) ClaimLogin(ctx context.Context) (j service.LiteLogin, err error) {
	db, err := r.audioDatabase()
	if err != nil {
		return j, err
	}
	err = db.QueryRowContext(ctx, "SELECT * FROM lite_claim_login()").
		Scan(&j.ID, &j.UnitID, &j.OrderID, &j.AccountID, &j.Attempt, &j.Retries, &j.Trace, &j.Email, &j.Name, &j.Sealed, &j.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return j, nil
	}
	return j, err
}

func (r *accountRepository) LoginActive(ctx context.Context, j service.LiteLogin) error {
	db, err := r.audioDatabase()
	if err != nil {
		return err
	}
	var active bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM lite_authorizations
 WHERE id=$1 AND attempts=$2 AND status='checking')`, j.ID, j.Attempt).Scan(&active)
	if err == nil && !active {
		return service.ErrLiteLoginChanged
	}
	return err
}

func (r *accountRepository) LoginProgress(ctx context.Context, j service.LiteLogin, step string) error {
	result, err := r.sql.ExecContext(ctx, `UPDATE lite_authorizations SET
 phase=CASE WHEN $3='' THEN phase ELSE $3 END,
 handoff_id=CASE WHEN $3='' THEN handoff_id WHEN $3='login_manual' THEN nullif($4,'')::uuid ELSE NULL END,
 updated_at=CASE WHEN $3='' THEN updated_at ELSE now() END,lease_until=now()+interval '3 minutes'
 WHERE id=$1 AND attempts=$2 AND status='checking'`, j.ID, j.Attempt, step, j.HandoffID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return service.ErrLiteLoginChanged
	}
	return err
}

func (r *accountRepository) CompleteLogin(ctx context.Context, j service.LiteLogin, credentials map[string]any) (int64, error) {
	data, err := json.Marshal(credentials)
	if err != nil {
		return 0, err
	}
	db, err := r.audioDatabase()
	if err != nil {
		return 0, err
	}
	var id int64
	if j.AccountID > 0 {
		err = db.QueryRowContext(ctx, "SELECT lite_complete_relogin($1,$2,$3,$4,$5,$6)", j.ID, j.Attempt, j.Trace, string(data), j.Version, j.UnitID).Scan(&id)
		if err == nil && id == 0 {
			return 0, service.ErrLiteLoginChanged
		}
	} else if j.UnitID == 0 {
		err = db.QueryRowContext(ctx, "SELECT lite_complete_new_account_login($1,$2,$3,$4)", j.ID, j.Attempt, j.Trace, string(data)).Scan(&id)
		if err == nil && id == 0 {
			return 0, service.ErrLiteLoginChanged
		}
	} else {
		err = db.QueryRowContext(ctx, `SELECT lite_complete_inventory_login($1,$2,$3,$4)`, j.ID, j.Attempt, j.Trace, string(data)).Scan(&id)
	}
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "P0001" {
		switch pg.Message {
		case "登录身份与原账号不一致", "登录身份与库存不一致", "登录身份与填写资料不一致":
			return 0, service.ErrLiteIdentity
		}
	}
	if err == nil {
		r.syncSchedulerAccountSnapshotDetached(ctx, id)
	}
	return id, err
}

func (r *accountRepository) FailLogin(ctx context.Context, j service.LiteLogin, reason string) error {
	db, err := r.audioDatabase()
	if err != nil {
		return err
	}
	var saved bool
	err = db.QueryRowContext(ctx, "SELECT lite_fail_login($1,$2,$3,$4,$5,$6)", j.ID, j.Attempt, reason, j.Trace, j.Version, j.RetryDelay(reason)).Scan(&saved)
	if err == nil && !saved {
		return service.ErrLiteLoginChanged
	}
	if err == nil && j.AccountID > 0 {
		r.syncSchedulerAccountSnapshotDetached(ctx, j.AccountID)
	}
	return err
}
