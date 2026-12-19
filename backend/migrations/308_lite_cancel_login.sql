-- 取消当前登录并清除重试与租约，保留账号凭据和既有二验隔离。
CREATE FUNCTION lite_cancel_login(request uuid,p jsonb) RETURNS bigint LANGUAGE plpgsql AS $$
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
   UPDATE lite_authorizations SET status='failed',reason='login_cancelled',phase='login_cancelled',
     retry_at=NULL,lease_until=NULL,automatic=false,updated_at=now() WHERE id=j.id;
 END IF;
 UPDATE lite_operations SET result=j.id WHERE request_id=request;
 INSERT INTO lite_activity(scope,step,outcome,account_id,order_id,job_id,info)
   VALUES('authorization','cancel_login','ok',j.account_id,(SELECT order_id FROM lite_units WHERE id=j.unit_id),j.id,
     jsonb_strip_nulls(jsonb_build_object('unit_id',j.unit_id,'before',j.status)));
 RETURN j.id;
END;
$$;
