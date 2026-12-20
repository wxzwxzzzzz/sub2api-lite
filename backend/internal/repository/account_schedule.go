package repository

import (
	entsql "entgo.io/ent/dialect/sql"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	dbpredicate "github.com/Wei-Shaw/sub2api/ent/predicate"
)

// Live queries and counts share the same [start, end) rule as Account.SchedulePausedAt.
// Use a predicate so the load sampler still fetches only ID, concurrency and load factor.
// The column is a qualified SQL identifier provided by the caller.
func scheduleOpenSQL(column string) string {
	return `(CASE WHEN ` + column + `->'account_schedule'->>'enabled' = 'true' THEN (
		SELECT CASE WHEN starts < ends THEN
			clock >= starts AND clock < ends AND jsonb_exists(days, lower(to_char(local_at, 'Dy')))
		WHEN clock >= starts THEN jsonb_exists(days, lower(to_char(local_at, 'Dy')))
		WHEN clock < ends THEN jsonb_exists(days, lower(to_char(local_at - interval '1 day', 'Dy')))
		ELSE false END
		FROM (SELECT rule->>'start' AS starts, rule->>'end' AS ends, rule->'days' AS days,
			local_at, to_char(local_at, 'HH24:MI') AS clock
			FROM (SELECT ` + column + `->'account_schedule' AS rule, now() AT TIME ZONE 'Asia/Shanghai' AS local_at) cfg
		) hours
	) ELSE true END)`
}

// Keep temporarily closed members in the long-lived scheduler snapshot.
func scheduleOpenPredicate() dbpredicate.Account {
	return func(s *entsql.Selector) {
		s.Where(entsql.ExprP(scheduleOpenSQL(s.C(dbaccount.FieldExtra))))
	}
}
