package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.LiteProxyDiagnostics = (*personalRepository)(nil)

func (r *personalRepository) LiteProxyForCheck(ctx context.Context, id, revision int64) (*service.Proxy, error) {
	var p service.Proxy
	err := r.db.QueryRowContext(ctx, `SELECT id,protocol,host,port,COALESCE(username,''),COALESCE(password,''),status
		FROM proxies WHERE id=$1 AND lite_revision=$2 AND NOT lite_global AND deleted_at IS NULL AND status='active'
		AND (expires_at IS NULL OR expires_at > now())`, id, revision).Scan(&p.ID, &p.Protocol, &p.Host, &p.Port, &p.Username, &p.Password, &p.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// A left join differentiates a stale revision (nil) from a node with no bindings ([]).
func (r *personalRepository) LiteProxyBindings(ctx context.Context, id, revision int64) ([]service.LiteProxyBinding, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT COALESCE(a.id,0),COALESCE(a.name,''),COALESCE(a.type,'')
		FROM proxies p LEFT JOIN accounts a ON a.proxy_id=p.id AND a.deleted_at IS NULL
		WHERE p.id=$1 AND p.lite_revision=$2 AND NOT p.lite_global AND p.deleted_at IS NULL ORDER BY a.id`, id, revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var accounts []service.LiteProxyBinding
	for rows.Next() {
		var a service.LiteProxyBinding
		if err := rows.Scan(&a.ID, &a.Name, &a.Type); err != nil {
			return nil, err
		}
		if a.ID == 0 {
			accounts = []service.LiteProxyBinding{}
		} else {
			accounts = append(accounts, a)
		}
	}
	return accounts, rows.Err()
}
