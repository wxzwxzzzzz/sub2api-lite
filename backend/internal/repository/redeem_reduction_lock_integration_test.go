//go:build integration

package repository

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type lockedReductionReadRepo struct {
	service.UserSubscriptionRepository
	beforeLock func()
	lockReads  atomic.Int32
}

func (r *lockedReductionReadRepo) GetByIDForUpdate(ctx context.Context, id int64) (*service.UserSubscription, error) {
	r.beforeLock()
	r.lockReads.Add(1)
	return r.UserSubscriptionRepository.GetByIDForUpdate(ctx, id)
}
func newReductionLockFixture(t *testing.T, name string) (*service.SubscriptionService, *lockedReductionReadRepo, *service.UserSubscription) {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	user, err := client.User.Create().SetEmail(name + "@example.com").SetPasswordHash("test").Save(ctx)
	require.NoError(t, err)
	group, err := client.Group.Create().SetName(name).Save(ctx)
	require.NoError(t, err)
	// The adjustment commits its own transaction; remove fixtures explicitly so
	// repository list/count tests cannot observe this test's subscriptions.
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), `DELETE FROM user_subscriptions WHERE user_id=$1`, user.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(context.Background(), `DELETE FROM groups WHERE id=$1`, group.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(context.Background(), `DELETE FROM users WHERE id=$1`, user.ID)
		require.NoError(t, err)
	})
	now := time.Now().UTC().Truncate(time.Microsecond)
	sub, err := client.UserSubscription.Create().SetUserID(user.ID).SetGroupID(group.ID).SetStartsAt(now.Add(-time.Hour)).SetExpiresAt(now.AddDate(0, 0, 10)).SetStatus(service.SubscriptionStatusActive).SetNotes("initial").Save(ctx)
	require.NoError(t, err)
	repo := &lockedReductionReadRepo{UserSubscriptionRepository: NewUserSubscriptionRepository(client)}
	return service.NewSubscriptionService(nil, repo, nil, client, nil), repo, userSubscriptionEntityToService(sub)
}

func TestSubscriptionReductionPreservesRenewal(t *testing.T) {
	subscriptions, repo, sub := newReductionLockFixture(t, "reduction-renewal")
	renewed := sub.ExpiresAt.AddDate(0, 0, 10)
	repo.beforeLock = func() {
		// Commit renewal on another connection before the adjustment locks the row.
		require.NoError(t, repo.UserSubscriptionRepository.ExtendExpiry(context.Background(), sub.ID, renewed))
		require.NoError(t, repo.UserSubscriptionRepository.UpdateNotes(context.Background(), sub.ID, "renewal"))
	}
	_, err := subscriptions.ExtendSubscription(t.Context(), sub.ID, -1)
	require.NoError(t, err)
	got, err := repo.GetByID(context.Background(), sub.ID)
	require.NoError(t, err)
	require.True(t, renewed.AddDate(0, 0, -1).Equal(got.ExpiresAt))
	require.Contains(t, got.Notes, "renewal")
	require.EqualValues(t, 1, repo.lockReads.Load())
}
func TestSubscriptionConcurrentReductionsBothApply(t *testing.T) {
	subscriptions, repo, sub := newReductionLockFixture(t, "reduction-concurrent")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	repo.beforeLock = func() {
		ready <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := subscriptions.ExtendSubscription(ctx, sub.ID, -1); results <- err }()
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("both deductions did not reach the read barrier")
		}
	}
	close(release)
	for range 2 {
		select {
		case err := <-results:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal("deductions did not finish")
		}
	}
	got, err := repo.GetByID(ctx, sub.ID)
	require.NoError(t, err)
	require.True(t, sub.ExpiresAt.AddDate(0, 0, -2).Equal(got.ExpiresAt))
	require.Equal(t, "initial", got.Notes)
	require.EqualValues(t, 2, repo.lockReads.Load())
}
