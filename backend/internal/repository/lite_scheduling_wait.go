package repository

import (
	"context"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Choose and register a queue in one operation. A burst should not send
// every caller to the same saturated account even when score.queue is zero.
// KEYS: pool tickets, this ticket's selected index, then (wait, slots, live)
// per allowed account. ARGV: unique ticket, pool bound, expiry and capacities.
var joinLiteWait = redis.NewScript(`
	local now=tonumber(redis.call('TIME')[1])
	local prior=redis.call('GET',KEYS[2])
	if prior then return {tonumber(prior),now} end
	redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf',now)
	local limit=tonumber(ARGV[2])
	if redis.call('ZCARD',KEYS[1])>=limit then return {0,now} end
	local best,depth=0,nil
	for i=3,#KEYS,3 do
		local waiting=redis.pcall('GET',KEYS[i])
		if waiting==false then waiting=0 end
		waiting=tonumber(waiting)
		local capacity=tonumber(ARGV[3+i/3])
		if waiting and waiting>=0 and waiting<limit and capacity>0 then
			local active=redis.call('ZCARD',KEYS[i+1])+redis.call('ZCARD',KEYS[i+2])
			local load=(waiting+active)/capacity
			if not depth or load<depth then
				best,depth=i/3,load
			end
		end
	end
	if best==0 then return {0,now} end
	redis.call('INCR',KEYS[3*best])
	redis.call('EXPIRE',KEYS[3*best],ARGV[3])
	redis.call('ZADD',KEYS[1],now+ARGV[3],ARGV[1])
	redis.call('EXPIRE',KEYS[1],ARGV[3])
	redis.call('SETEX',KEYS[2],ARGV[3],best)
	return {best,now}
`)

var leaveLiteWait = redis.NewScript(`
	local pos=tonumber(redis.call('GET',KEYS[2]))
	if not pos then return 0 end
	local key=KEYS[3*pos]
	if tonumber(redis.call('GET',key) or '0')>0 then
		redis.call('DECR',key)
	end
	redis.call('ZREM',KEYS[1],ARGV[1])
	redis.call('DEL',KEYS[2])
	return pos
`)

func schedulingWaitKeys(group int64, ticket string, accounts []service.AccountWithConcurrency) []string {
	pool := "lite:scheduling:wait:" + strconv.FormatInt(group, 10)
	keys := make([]string, 0, 2+3*len(accounts))
	keys = append(keys, pool, pool+":"+ticket)
	for _, a := range accounts {
		keys = append(keys, accountWaitKey(a.ID), accountSlotKey(a.ID), liveAccountSlotKey(a.ID))
	}
	return keys
}

func (c *concurrencyCache) JoinLiteWait(ctx context.Context, group int64, accounts []service.AccountWithConcurrency, ticket string, limit int) (int64, error) {
	ttl := max(c.waitQueueTTLSeconds, 35)
	args := []any{ticket, limit, ttl}
	for _, a := range accounts {
		args = append(args, a.MaxConcurrency)
	}
	pos, now, err := runScriptInt64Pair(ctx, c.rdb, joinLiteWait, schedulingWaitKeys(group, ticket, accounts), args...)
	if err != nil || pos < 1 || pos > int64(len(accounts)) {
		return 0, err
	}
	id := accounts[pos-1].ID
	c.touchActiveIndexAt(ctx, accountActiveIndexKey, id, now+int64(ttl))
	return id, nil
}

func (c *concurrencyCache) LeaveLiteWait(ctx context.Context, group int64, accounts []service.AccountWithConcurrency, ticket string) error {
	pos, err := leaveLiteWait.Run(ctx, c.rdb, schedulingWaitKeys(group, ticket, accounts), ticket).Int()
	if err == nil && pos > 0 && pos <= len(accounts) {
		c.refreshAccountActiveIndex(ctx, accounts[pos-1].ID)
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
