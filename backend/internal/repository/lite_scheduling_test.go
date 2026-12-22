//go:build unit

package repository

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func schedulingRedis(t *testing.T) *concurrencyCache {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewConcurrencyCache(client, 1, 60).(*concurrencyCache)
}

func TestLiteSchedulingOneReservation(t *testing.T) {
	c := schedulingRedis(t)
	ctx := t.Context()
	limits := []service.AccountWithConcurrency{{ID: 1, MaxConcurrency: 1}, {ID: 2, MaxConcurrency: 1}}
	plan := &service.LiteSchedulingChoice{Scores: []service.LiteSchedulingScore{{Cost: 1}, {}}, LoadWeight: 1}
	choice := service.WithLiteSchedulingChoice(ctx, plan)
	id, err := c.AcquireLeastBusyAccount(choice, limits, "observe")
	require.NoError(t, err)
	require.EqualValues(t, 1, id)
	require.EqualValues(t, 2, plan.Suggested)
	require.EqualValues(t, 1, plan.Baseline)
	require.Zero(t, c.rdb.ZCard(ctx, accountSlotKey(2)).Val())
	require.NoError(t, c.ReleaseAccountSlot(ctx, id, "observe"))
	plan.Enforce = true
	id, err = c.AcquireLeastBusyAccount(choice, limits, "apply")
	require.NoError(t, err)
	require.EqualValues(t, 2, id)
	plan.Scores[0].Cost = 0
	retry, err := c.AcquireLeastBusyAccount(choice, limits, "apply")
	require.NoError(t, err)
	require.Equal(t, id, retry)
	require.Zero(t, c.rdb.ZCard(ctx, accountSlotKey(1)).Val())
	require.EqualValues(t, 1, c.rdb.ZCard(ctx, accountSlotKey(2)).Val())
	plan.Pin = 2
	id, err = c.AcquireLeastBusyAccount(choice, limits, "other")
	require.NoError(t, err)
	require.Zero(t, id)
	require.EqualValues(t, 2, plan.WaitID)
	plan.Pin = 0
	plan.Scores[0].Excluded = true
	id, err = c.AcquireLeastBusyAccount(choice, limits, "disallowed")
	require.NoError(t, err)
	require.Zero(t, id)
}

func TestLiteSchedulingSharedAffinity(t *testing.T) {
	c := schedulingRedis(t)
	ctx := t.Context()
	for _, tc := range []struct {
		name           string
		owner          int
		bonus, extra   float64
		busy           bool
		tier, priority int
		want           int64
	}{
		{"relaxed", 0, 0, .15, false, 0, 0, 2},
		{"preferred close", 1, .25, .15, false, 0, 0, 1},
		{"preferred costly", 1, .25, .5, false, 0, 0, 2},
		{"strict same tier", 1, -1, .5, false, 0, 0, 1},
		{"strict busy", 1, -1, .5, true, 0, 0, 2},
		{"strict different tier", 1, -1, .5, false, 1, 0, 2},
		{"strict unhealthy", 1, -1, .5, false, -1, 0, 2},
		{"strict priority", 1, -1, .5, false, 0, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.busy {
				require.NoError(t, c.rdb.ZAdd(ctx, liveAccountSlotKey(1), redis.Z{Member: "live", Score: float64(time.Now().Unix())}).Err())
				t.Cleanup(func() { c.rdb.Del(ctx, liveAccountSlotKey(1)) })
			}
			plan := &service.LiteSchedulingChoice{Enforce: true, SoftOwner: tc.owner, SoftBonus: tc.bonus, LoadWeight: 1,
				Scores: []service.LiteSchedulingScore{{Cost: tc.extra, Tier: tc.tier, Priority: tc.priority}, {}}}
			limits := []service.AccountWithConcurrency{{ID: 1, MaxConcurrency: 2}, {ID: 2, MaxConcurrency: 2}}
			id, err := c.AcquireLeastBusyAccount(service.WithLiteSchedulingChoice(ctx, plan), limits, "soft")
			require.NoError(t, err)
			require.Equal(t, tc.want, id)
			require.NoError(t, c.ReleaseAccountSlot(ctx, id, "soft"))
		})
	}
}

func TestLiteSchedulingBalancedBurst(t *testing.T) {
	c := schedulingRedis(t)
	ctx := t.Context()
	var accounts []service.AccountWithConcurrency
	for i := range 20 {
		id := int64(i + 1)
		accounts = append(accounts, service.AccountWithConcurrency{ID: id, MaxConcurrency: 1})
		require.NoError(t, c.rdb.ZAdd(ctx, accountSlotKey(id), redis.Z{Score: float64(time.Now().Unix()), Member: "busy"}).Err())
	}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			ticket := string(rune('A' + i))
			id, err := c.JoinLiteWait(ctx, 7, accounts, ticket, 100)
			if err != nil || id == 0 {
				t.Error("unexpected rejection", err)
			}
			again, err := c.JoinLiteWait(ctx, 7, accounts, ticket, 100)
			if err != nil || again != id {
				t.Error("ticket lost original target", err)
			}
		})
	}
	wg.Wait()
	for _, a := range accounts {
		n, err := c.GetAccountWaitingCount(ctx, a.ID)
		require.NoError(t, err)
		require.Equal(t, 2, n)
	}
	for i := range 40 {
		require.NoError(t, c.LeaveLiteWait(ctx, 7, accounts, string(rune('A'+i))))
	}
	for _, a := range accounts {
		n, err := c.GetAccountWaitingCount(ctx, a.ID)
		require.NoError(t, err)
		require.Zero(t, n)
	}
}

func TestLiteSchedulingConcurrentWaitTickets(t *testing.T) {
	c := schedulingRedis(t)
	ctx := context.Background()
	var admitted atomic.Int64
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			targets := []service.AccountWithConcurrency{{ID: int64(1 + i%2), MaxConcurrency: 1}}
			ticket := string(rune('A' + i))
			ok, err := c.JoinLiteWait(ctx, 3, targets, ticket, 3)
			if err != nil {
				t.Error(err)
			}
			if ok != 0 {
				admitted.Add(1)
			}
			retry, err := c.JoinLiteWait(ctx, 3, targets, ticket, 3)
			if err != nil || ok != retry {
				t.Error("non-idempotent queue admission", err)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 3, admitted.Load())
	for i := range 20 {
		for range 2 {
			require.NoError(t, c.LeaveLiteWait(ctx, 3, []service.AccountWithConcurrency{{ID: int64(1 + i%2), MaxConcurrency: 1}}, string(rune('A'+i))))
		}
	}
	for _, id := range []int64{1, 2} {
		n, err := c.GetAccountWaitingCount(ctx, id)
		require.NoError(t, err)
		require.Zero(t, n)
	}
	require.Zero(t, c.rdb.ZCard(ctx, schedulingWaitKeys(3, "", nil)[0]).Val())
}
