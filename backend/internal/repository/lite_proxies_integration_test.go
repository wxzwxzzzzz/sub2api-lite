//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestLiteProxyAccountChoices(t *testing.T) {
	ctx := t.Context()
	workspace := NewPersonalRepository(liteEntClient, liteDB, nil)
	repo := newAccountRepositoryWithSQL(liteEntClient, liteDB, nil)
	t.Cleanup(func() {
		require.NoError(t, workspace.SaveProxy(context.Background(), "", 0))
		_, err := liteDB.Exec(`DELETE FROM proxies WHERE name IN ('lab-node','lab-other','HTTP')`)
		require.NoError(t, err)
	})
	inherited := liteRecoveryAccount(t)
	require.NoError(t, workspace.SaveProxy(ctx, "127.0.0.1", 18100))
	nodeInput := service.LiteProxyInput{Name: "lab-node", Protocol: "http", Host: "127.0.0.1", Port: 18101, Status: "active", Username: "test-user", Password: "test-password"}
	saved, err := workspace.SaveLiteProxy(ctx, 0, nodeInput)
	require.NoError(t, err)
	fixed := liteRecoveryAccount(t)
	direct := liteRecoveryAccount(t)
	noProxy := int64(-1)
	bind := func(id int64, choice *int64) {
		t.Helper()
		a, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		require.NoError(t, repo.UpdateSelectedFields(ctx, a, service.AccountEditFields{LiteProxyChoice: choice}))
	}
	bind(fixed.ID, &saved.ID)
	bind(direct.ID, &noProxy)
	check := func(id, choice int64, port int) {
		t.Helper()
		a, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		require.Equal(t, choice, a.LiteProxyChoice())
		p, err := repo.ResolveLiteProxy(ctx, id, 0)
		require.NoError(t, err)
		if port == 0 {
			require.Nil(t, p)
			require.Nil(t, a.ProxyID)
			return
		}
		require.NotNil(t, p)
		require.NotNil(t, a.Proxy)
		require.Equal(t, port, a.Proxy.Port)
		require.Equal(t, port, p.Port)
	}
	check(inherited.ID, 0, 18100)
	check(fixed.ID, saved.ID, 18101)
	check(direct.ID, noProxy, 0)
	// Neither a stale snapshot nor untrusted extra can change the binding.
	fixed.Extra = map[string]any{service.LiteProxyChoiceKey: float64(-1)}
	require.NoError(t, repo.Update(ctx, fixed))
	check(fixed.ID, saved.ID, 18101)
	require.NoError(t, workspace.SaveProxy(ctx, "127.0.0.1", 18102))
	check(inherited.ID, 0, 18102)
	check(fixed.ID, saved.ID, 18101)
	check(direct.ID, noProxy, 0)
	require.NoError(t, workspace.SaveProxy(ctx, "", 0))
	check(inherited.ID, 0, 0)
	check(fixed.ID, saved.ID, 18101)
	require.ErrorIs(t, workspace.DeleteLiteProxy(ctx, saved.ID, saved.Revision), service.ErrLiteProxyBound)
	nodeInput.Revision = saved.Revision
	nodeInput.Status = "inactive"
	_, err = workspace.SaveLiteProxy(ctx, saved.ID, nodeInput)
	require.ErrorIs(t, err, service.ErrLiteProxyBound)
	nodeInput.Status = "active"
	nodeInput.Username, nodeInput.Password = "", ""
	nodeInput.Port++
	_, err = workspace.SaveLiteProxy(ctx, saved.ID, nodeInput)
	require.ErrorIs(t, err, service.ErrLiteProxyAuthRequired)
	nodeInput.Port--
	nodeInput.Name = "lab-other"
	current, err := workspace.SaveLiteProxy(ctx, saved.ID, nodeInput)
	require.NoError(t, err)
	require.True(t, current.HasAuth)
	require.EqualValues(t, 1, current.AccountCount)
	require.ErrorIs(t, workspace.DeleteLiteProxy(ctx, saved.ID, saved.Revision), service.ErrLiteProxyChanged)
	nodeInput.Revision = current.Revision
	nodeInput.Port = 18103
	nodeInput.ClearAuth = true
	current, err = workspace.SaveLiteProxy(ctx, saved.ID, nodeInput)
	require.NoError(t, err)
	require.False(t, current.HasAuth)
	check(fixed.ID, saved.ID, 18103)
	items, err := workspace.ListLiteProxies(ctx)
	require.NoError(t, err)
	raw, err := json.Marshal(items)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "username")
	require.NotContains(t, string(raw), "password")
	var choice int64
	_, err = repo.BulkUpdate(ctx, []int64{fixed.ID, direct.ID}, service.AccountBulkUpdate{ProxyID: &choice})
	require.NoError(t, err)
	check(fixed.ID, 0, 0)
	require.NoError(t, workspace.DeleteLiteProxy(ctx, saved.ID, current.Revision))
	_, err = repo.ResolveLiteProxy(ctx, 0, saved.ID)
	require.ErrorIs(t, err, service.ErrLiteProxyUnavailable)
	var one int64
	err = liteDB.QueryRowContext(ctx, `UPDATE accounts SET lite_proxy_choice=$2 WHERE id=$1 RETURNING id`, fixed.ID, saved.ID).Scan(&one)
	require.Error(t, err)
	require.NotErrorIs(t, err, sql.ErrNoRows)
	check(fixed.ID, 0, 0)
}
