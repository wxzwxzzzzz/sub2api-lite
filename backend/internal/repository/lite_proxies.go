package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const liteProxyColumns = `p.id, p.name, p.protocol, p.host, p.port, p.status,
    COALESCE(p.username,'') <> '' AND COALESCE(p.password,'') <> '', p.lite_revision, p.max_ws_connections,
    (SELECT count(*) FROM accounts a WHERE a.proxy_id=p.id AND a.deleted_at IS NULL)`

func scanLiteProxy(row interface{ Scan(...any) error }) (service.LiteProxyNode, error) {
	var n service.LiteProxyNode
	err := row.Scan(&n.ID, &n.Name, &n.Protocol, &n.Host, &n.Port, &n.Status, &n.HasAuth, &n.Revision, &n.MaxWSConnections, &n.AccountCount)
	return n, err
}

func (r *personalRepository) ListLiteProxies(ctx context.Context) ([]service.LiteProxyNode, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+liteProxyColumns+` FROM proxies p WHERE p.deleted_at IS NULL AND NOT p.lite_global ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := make([]service.LiteProxyNode, 0)
	for rows.Next() {
		n, err := scanLiteProxy(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

func (r *personalRepository) SaveLiteProxy(ctx context.Context, id int64, in service.LiteProxyInput) (*service.LiteProxyNode, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	return r.mutateLiteProxy(ctx, id, in.Revision, &in)
}

func (r *personalRepository) DeleteLiteProxy(ctx context.Context, id, revision int64) error {
	_, err := r.mutateLiteProxy(ctx, id, revision, nil)
	return err
}

func (r *personalRepository) mutateLiteProxy(ctx context.Context, id, revision int64, in *service.LiteProxyInput) (*service.LiteProxyNode, error) {
	var releaseCapacityEdit func()
	if id > 0 && in != nil && in.MaxWSConnections != nil {
		unlock, err := service.LockLiteProxyWSCapacityUpdate(ctx, id)
		if err != nil {
			return nil, err
		}
		releaseCapacityEdit = unlock
	}
	release := func() {
		if releaseCapacityEdit != nil {
			releaseCapacityEdit()
			releaseCapacityEdit = nil
		}
	}
	defer release()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if id == 0 && in != nil {
		err = tx.QueryRowContext(ctx, `INSERT INTO proxies(name,protocol,host,port,status,username,password,max_ws_connections)
            VALUES($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),COALESCE($8::int,0)) RETURNING id`, in.Name, in.Protocol, in.Host, in.Port, in.Status, in.Username, in.Password, in.MaxWSConnections).Scan(&id)
	} else {
		// Lock in the same order as imports/edits. No racing account can bind
		// between the reference check and a disable or soft delete.
		if _, err = tx.ExecContext(ctx, `LOCK TABLE accounts IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return nil, err
		}
		current, readErr := scanLiteProxy(tx.QueryRowContext(ctx, `SELECT `+liteProxyColumns+` FROM proxies p
            WHERE id=$1 AND NOT lite_global AND deleted_at IS NULL FOR UPDATE`, id))
		if errors.Is(readErr, sql.ErrNoRows) {
			return nil, service.ErrProxyNotFound
		}
		if readErr != nil {
			return nil, readErr
		}
		if current.Revision != revision {
			return nil, service.ErrLiteProxyChanged
		}
		if current.AccountCount > 0 && (in == nil || in.Status != service.StatusActive) {
			return nil, service.ErrLiteProxyBound
		}
		if in != nil && current.HasAuth && !in.ClearAuth && in.Username == "" &&
			(in.Host != current.Host || in.Port != current.Port || in.Protocol != current.Protocol) {
			return nil, service.ErrLiteProxyAuthRequired
		}
		if in == nil {
			_, err = tx.ExecContext(ctx, `UPDATE proxies SET deleted_at=now(),updated_at=now(),username=NULL,password=NULL WHERE id=$1`, id)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE proxies SET name=$2,protocol=$3,host=$4,port=$5,status=$6,
                username=CASE WHEN $9 THEN NULL WHEN $7='' THEN username ELSE $7 END,
                password=CASE WHEN $9 THEN NULL WHEN $8='' THEN password ELSE $8 END,
                max_ws_connections=COALESCE($10::int,max_ws_connections),
                lite_revision=lite_revision+1,updated_at=now() WHERE id=$1`, id, in.Name, in.Protocol, in.Host, in.Port, in.Status, in.Username, in.Password, in.ClearAuth, in.MaxWSConnections)
		}
	}
	if err != nil {
		var pg *pq.Error
		if errors.As(err, &pg) && pg.Constraint == "lite_proxy_node_name" {
			return nil, service.ErrLiteProxyName
		}
		return nil, err
	}
	if in == nil {
		return nil, tx.Commit()
	}
	node, err := scanLiteProxy(tx.QueryRowContext(ctx, `SELECT `+liteProxyColumns+` FROM proxies p WHERE p.id=$1`, id))
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `UPDATE accounts SET updated_at=now() WHERE proxy_id=$1 AND deleted_at IS NULL RETURNING id`, id)
	if err != nil {
		return nil, err
	}
	if err = r.commitProxyAccounts(ctx, tx, rows, func() error {
		err := tx.Commit()
		release()
		return err
	}); err != nil {
		return nil, err
	}
	return &node, nil
}

func (r *personalRepository) commitProxyAccounts(ctx context.Context, tx *sql.Tx, rows *sql.Rows, commit func() error) error {
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) > 0 {
		if err := enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountBulkChanged, nil, nil, map[string]any{"account_ids": ids}); err != nil {
			return err
		}
	}
	if err := commit(); err != nil {
		return err
	}
	syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	r.accounts.syncSchedulerAccountSnapshots(syncCtx, ids)
	return nil
}

func (r *accountRepository) ResolveLiteProxy(ctx context.Context, accountID, choice int64) (*service.Proxy, error) {
	return resolveLiteProxy(ctx, r.sql, accountID, choice)
}
func (r *proxyRepository) ResolveLiteProxy(ctx context.Context, accountID, choice int64) (*service.Proxy, error) {
	return resolveLiteProxy(ctx, r.sql, accountID, choice)
}

// Resolve against the authoritative binding just before a network operation. The
// LEFT JOIN distinguishes an intentionally direct account from a missing node.
func resolveLiteProxy(ctx context.Context, q sqlExecutor, accountID, choice int64) (*service.Proxy, error) {
	const lookup = `SELECT a.choice, a.proxy_id, COALESCE(p.id,0),COALESCE(p.name,''),COALESCE(p.protocol,''),
        COALESCE(p.host,''),COALESCE(p.port,0),COALESCE(p.username,''),COALESCE(p.password,''),COALESCE(p.status,''),
        COALESCE(p.max_ws_connections,0)
        FROM (SELECT lite_proxy_choice AS choice,proxy_id FROM accounts WHERE id=$1 AND deleted_at IS NULL
              UNION ALL SELECT $2::bigint,CASE WHEN $2>0 THEN $2 WHEN $2=0 THEN
                 (SELECT id FROM proxies WHERE lite_global AND deleted_at IS NULL AND status='active') END WHERE $1=0) a
        LEFT JOIN proxies p ON p.id=a.proxy_id AND p.lite_global=(a.choice=0) AND p.deleted_at IS NULL
            AND p.status='active' AND (p.expires_at IS NULL OR p.expires_at>now())`
	rows, err := q.QueryContext(ctx, lookup, accountID, choice)
	if err != nil {
		return nil, service.ErrLiteProxyUnavailable
	}
	defer rows.Close()
	var id sql.NullInt64
	var p service.Proxy
	if !rows.Next() || rows.Scan(&choice, &id, &p.ID, &p.Name, &p.Protocol, &p.Host, &p.Port, &p.Username, &p.Password, &p.Status, &p.MaxWSConnections) != nil {
		return nil, service.ErrLiteProxyUnavailable
	}
	if !id.Valid && (choice == 0 || choice == service.LiteProxyDirect) {
		return nil, nil
	}
	if p.ID == 0 || (choice != 0 && choice != p.ID) || !service.ValidLiteProxy(&p) {
		return nil, service.ErrLiteProxyUnavailable
	}
	return &p, nil
}
