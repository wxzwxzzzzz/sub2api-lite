package repository

import (
	"context"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Group tickets bound the whole pool, including requests queued on different
// accounts. Share the normal account counter with the current load view.
// Only the caller that removes the ticket decrements the counter.
var joinLiteWait = redis.NewScript(`
    local now=tonumber(redis.call('TIME')[1])
    redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf',now)
    if redis.call('ZSCORE',KEYS[1],ARGV[1]) then return {1,now} end
    local waiting=tonumber(redis.call('GET',KEYS[2]) or '0')
    local limit=tonumber(ARGV[2])
    if not waiting or waiting<0 or waiting>=limit or redis.call('ZCARD',KEYS[1])>=limit then
        return {0,now}
    end
    redis.call('INCR',KEYS[2])
    redis.call('EXPIRE',KEYS[2],ARGV[3])
    redis.call('ZADD',KEYS[1],now+ARGV[3],ARGV[1])
    redis.call('EXPIRE',KEYS[1],ARGV[3])
    return {1,now}
`)

var leaveLiteWait = redis.NewScript(`
    if redis.call('ZREM',KEYS[1],ARGV[1])==1 and tonumber(redis.call('GET',KEYS[2]) or '0')>0 then
        redis.call('DECR',KEYS[2])
    end
    return 1
`)

func schedulingWaitKeys(group, id int64) []string {
	return []string{"lite:scheduling:wait:" + strconv.FormatInt(group, 10), accountWaitKey(id)}
}

func (c *concurrencyCache) JoinLiteWait(ctx context.Context, group, id int64, ticket string, limit int) (bool, error) {
	ttl := max(c.waitQueueTTLSeconds, 35)
	accepted, now, err := runScriptInt64Pair(ctx, c.rdb, joinLiteWait, schedulingWaitKeys(group, id), ticket, limit, ttl)
	if err == nil && accepted == 1 {
		c.touchActiveIndexAt(ctx, accountActiveIndexKey, id, now+int64(ttl))
	}
	return accepted == 1, err
}

func (c *concurrencyCache) LeaveLiteWait(ctx context.Context, group, id int64, ticket string) error {
	err := leaveLiteWait.Run(ctx, c.rdb, schedulingWaitKeys(group, id), ticket).Err()
	if err == nil {
		c.refreshAccountActiveIndex(ctx, id)
	}
	return err
}

// A cancelled command can lose its reply after Redis executed the script.
// The single request ID is unique across attempts. Never clear other slots.
func (c *concurrencyCache) releaseUnconfirmedSlot(candidates []service.AccountWithConcurrency, requestID string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	pipe := c.rdb.Pipeline()
	for _, candidate := range candidates {
		pipe.ZRem(ctx, accountSlotKey(candidate.ID), requestID)
	}
	_, _ = pipe.Exec(ctx)
}
