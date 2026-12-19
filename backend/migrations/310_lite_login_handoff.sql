-- Only the round identifier is persisted. Socket paths and viewer state stay in memory.
ALTER TABLE lite_authorizations ADD COLUMN IF NOT EXISTS handoff_id uuid;

CREATE OR REPLACE FUNCTION lite_cancel_login(request uuid,p jsonb) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE j lite_authorizations; old lite_operations;
 fp bytea:=sha256(convert_to(p::text,'UTF8'));
BEGIN
 PERFORM set_config('lite.trace_id',request::text,true);
 INSERT INTO lite_operations(request_id,action,fingerprint) VALUES(request,'cancel_login',fp) ON CONFLICT DO NOTHING;
 IF NOT FOUND THEN
   SELECT * INTO STRICT old FROM lite_operations WHERE request_id=request;
   IF old.action<>'cancel_login' OR old.fingerprint<>fp THEN RAISE EXCEPTION '请求编号已被其他操作使用'; END IF;
   RETURN old.result;
 END IF;
 SELECT * INTO j FROM lite_authorizations WHERE id=(p->>'job_id')::bigint FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION '登录任务不存在'; END IF;
 IF j.status IN ('login','checking','renew','verify') THEN
   -- A job can be queued again before attempts increments. Check the timestamp
   -- for queued jobs and the round ID for a browser already awaiting input.
   IF (p->>'attempt')::integer IS DISTINCT FROM j.attempts
      OR (j.status<>'checking' AND (p->>'updated_at')::timestamptz IS DISTINCT FROM j.updated_at)
      OR (p->>'handoff_id')::uuid IS DISTINCT FROM
         (CASE WHEN j.phase='login_manual' THEN j.handoff_id ELSE NULL END) THEN
     RAISE EXCEPTION '登录任务已变化，请刷新后重试';
   END IF;
   UPDATE lite_authorizations SET handoff_id=NULL,status='failed',reason='login_cancelled',phase='login_cancelled',
     retry_at=NULL,lease_until=NULL,automatic=false,updated_at=now() WHERE id=j.id;
 END IF;
 UPDATE lite_operations SET result=j.id WHERE request_id=request;
 INSERT INTO lite_activity(scope,step,outcome,account_id,order_id,job_id,info)
   VALUES('authorization','cancel_login','ok',j.account_id,(SELECT order_id FROM lite_units WHERE id=j.unit_id),j.id,
     jsonb_strip_nulls(jsonb_build_object('unit_id',j.unit_id,'before',j.status)));
 RETURN j.id;
END;
$$;
