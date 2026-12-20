//go:build integration

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestLiteChannelMembershipAndKeyIsolation(t *testing.T) {
	ctx := t.Context()
	owner := mustCreateUser(t, liteEntClient, &service.User{Role: service.RoleAdmin})
	t.Cleanup(func() {
		_, err := liteDB.Exec(`DELETE FROM users WHERE id=$1`, owner.ID)
		require.NoError(t, err)
	})
	require.NoError(t, ensureSimpleModeDefaultGroups(ctx, liteEntClient))
	require.NoError(t, ensurePersonalKey(ctx, liteEntClient, ""))
	repo := NewPersonalRepository(liteEntClient, liteDB, nil)
	mainKey, err := repo.Key(ctx, owner.ID)
	require.NoError(t, err)
	initial, err := repo.ListChannels(ctx, owner.ID)
	require.NoError(t, err)
	require.Len(t, initial.Items, 1)
	primary := initial.Items[0]
	require.True(t, primary.Default)
	a := liteRecoveryAccount(t)
	b := liteRecoveryAccount(t)
	add := func(ch service.LiteChannelConfig) int64 {
		t.Helper()
		key, err := service.GeneratePersonalKey("")
		require.NoError(t, err)
		id, _, err := repo.SaveChannel(ctx, owner.ID, 0, ch, key)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := liteDB.Exec(`DELETE FROM groups WHERE id=$1`, id)
			require.NoError(t, err)
		})
		return id
	}
	picked := service.LiteChannelConfig{Name: "Selected", Enabled: true, AccountIDs: []int64{a.ID}}
	one := add(picked)
	two := add(service.LiteChannelConfig{Name: "All", Enabled: true, AllAccounts: true})
	_, err = liteDB.ExecContext(ctx, `INSERT INTO account_groups (account_id,group_id) VALUES ($1,$2)`, b.ID, primary.ID)
	require.NoError(t, err)
	c := liteRecoveryAccount(t)
	_, err = liteDB.ExecContext(ctx, `INSERT INTO account_groups (account_id,group_id) VALUES ($1,$2)`, c.ID, primary.ID)
	require.NoError(t, err)
	list, err := repo.ListChannels(ctx, owner.ID)
	require.NoError(t, err)
	require.Len(t, list.Items, 3)
	require.Equal(t, []int64{a.ID}, list.Items[1].AccountIDs)
	require.Contains(t, list.Items[2].AccountIDs, c.ID)
	otherKey, err := repo.ChannelKey(ctx, owner.ID, two)
	require.NoError(t, err)
	require.NotEqual(t, mainKey, otherKey)
	picked.Revision = list.Items[1].Revision
	picked.AccountIDs = []int64{b.ID}
	_, _, err = repo.SaveChannel(ctx, owner.ID, one, picked, "")
	require.NoError(t, err)
	_, err = repo.DeleteChannel(ctx, owner.ID, one, picked.Revision)
	require.ErrorIs(t, err, service.ErrLiteChannelChanged)
	_, err = repo.DeleteChannel(ctx, owner.ID, primary.ID, primary.Revision)
	require.ErrorIs(t, err, service.ErrLiteChannelDefault)
	_, err = repo.DeleteChannel(ctx, owner.ID, one, picked.Revision+1)
	require.NoError(t, err)
	_, err = repo.ChannelKey(ctx, owner.ID, one)
	require.ErrorIs(t, err, service.ErrLiteChannelMissing)
	require.NoError(t, ensurePersonalKey(ctx, liteEntClient, ""))
	key, err := repo.Key(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, mainKey, key)
	key, err = repo.ChannelKey(ctx, owner.ID, two)
	require.NoError(t, err)
	require.Equal(t, otherKey, key)
}
