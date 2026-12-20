-- Business responses report seconds until reset. Responses arrive after
-- different delays, so their projected reset timestamps can drift. Keep a
-- monotonic series only when every reset is still in the future and the
-- spread fits the observed sample interval (allow 3s for rounded counters).
CREATE OR REPLACE FUNCTION lite_window_metrics(aid bigint, cutoff timestamptz)
RETURNS TABLE(peak integer,starts bigint,busy_ms numeric,minutes bigint,
    five_rate numeric,seven_rate numeric,first_sample timestamptz,last_sample timestamptz)
LANGUAGE sql STABLE AS $$
 WITH samples AS (
    SELECT *,lag(five_used) OVER w AS f0,lag(seven_used) OVER w AS s0
    FROM lite_quota_samples
    WHERE account_id=aid AND observed_at BETWEEN cutoff-interval '10 minutes' AND cutoff
    WINDOW w AS (ORDER BY observed_at)
 ), q AS (
    SELECT min(observed_at) AS t0,max(observed_at) AS t1,
      CASE WHEN count(five_used)=count(*) AND count(five_reset)=count(*) AND max(five_reset)-min(five_reset)<=max(observed_at)-min(observed_at)+interval '3 seconds'
        AND min(five_reset)>max(observed_at) AND NOT coalesce(bool_or(five_used<f0),false) THEN max(five_used)-min(five_used) END AS f,
      CASE WHEN count(seven_used)=count(*) AND count(seven_reset)=count(*) AND max(seven_reset)-min(seven_reset)<=max(observed_at)-min(observed_at)+interval '3 seconds'
        AND min(seven_reset)>max(observed_at) AND NOT coalesce(bool_or(seven_used<s0),false) THEN max(seven_used)-min(seven_used) END AS s
    FROM samples
 ), l AS (
    SELECT max(peak) p,sum(starts) n,sum(busy_ms) b,count(distinct minute) m
    FROM lite_account_load WHERE account_id=aid AND minute>=date_trunc('minute',cutoff)-interval '10 minutes'
      AND minute<date_trunc('minute',cutoff)
 )
 SELECT p,n,b,m,round(f::numeric*60/nullif(extract(epoch FROM t1-t0),0),3),
    round(s::numeric*60/nullif(extract(epoch FROM t1-t0),0),3),t0,t1 FROM q CROSS JOIN l
$$;
