-- 仅使用隔离库中的合成账号，覆盖取消与重试、旧结果保存、再次登录的边界。
BEGIN;
DO $$
DECLARE aid bigint; jid bigint; request uuid; k record; confirmed jsonb; creds jsonb;
 payload jsonb; oid bigint; uid bigint; inventory_job bigint;
BEGIN
 INSERT INTO accounts(name,platform,type,credentials) VALUES('Cancellation test','openai','oauth',
   '{"email":"cancel@example.invalid","chatgpt_account_id":"cancel-test","access_token":"old","refresh_token":"old-refresh"}') RETURNING id INTO aid;
 INSERT INTO lite_authorizations(account_id,status,reason,phase,automatic)
   VALUES(aid,'failed','email_verification_required','login_failed',true) RETURNING id INTO jid;
 SELECT snapshot INTO STRICT confirmed FROM lite_current_access WHERE account_id=aid;
 payload:=jsonb_build_object('account_id',aid,'items',jsonb_build_array(jsonb_build_object(
   'email','cancel@example.invalid','fingerprint','cancel-material','sealed','encrypted')));
 ASSERT lite_queue_account_login(gen_random_uuid(),payload)=jid;
 SELECT jsonb_build_object('job_id',jid,'attempt',attempts,'updated_at',updated_at)
 INTO payload FROM lite_authorizations WHERE id=jid;
 request:=gen_random_uuid();
 ASSERT lite_cancel_login(request,payload)=jid;
 ASSERT lite_cancel_login(request,payload)=jid;
 ASSERT (SELECT status='failed' AND reason='login_cancelled' AND phase='login_cancelled'
   AND retry_at IS NULL AND lease_until IS NULL AND NOT automatic FROM lite_authorizations WHERE id=jid);
 ASSERT (SELECT snapshot=confirmed FROM lite_current_access WHERE account_id=aid);
 ASSERT (SELECT status='error' AND NOT schedulable AND credentials->>'access_token'='old' FROM accounts WHERE id=aid);
 ASSERT NOT EXISTS(SELECT FROM lite_claim_login());
 ASSERT (SELECT count(*)=1 FROM lite_activity WHERE trace_id=request::text AND step='cancel_login');

 ASSERT lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',aid))=jid;
 -- 重放旧取消请求只返回旧结果，不取消后来主动发起的登录。
 ASSERT lite_cancel_login(request,payload)=jid;
 ASSERT (SELECT status='login' FROM lite_authorizations WHERE id=jid);
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid;
 -- A delayed command with a new request ID cannot cancel a later attempt.
 BEGIN
   PERFORM lite_cancel_login(gen_random_uuid(),payload);
   RAISE EXCEPTION 'stale attempt accepted';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM='登录任务已变化，请刷新后重试'; END;
 UPDATE lite_authorizations SET phase='login_manual',handoff_id=gen_random_uuid() WHERE id=jid;
 SELECT jsonb_build_object('job_id',jid,'attempt',attempts,'handoff_id',handoff_id)
 INTO payload FROM lite_authorizations WHERE id=jid;
 ASSERT lite_book_details()->'jobs' @> jsonb_build_array(jsonb_build_object('id',jid,'handoff_id',payload->>'handoff_id'));
 UPDATE lite_authorizations SET handoff_id=gen_random_uuid() WHERE id=jid;
 BEGIN
   PERFORM lite_cancel_login(gen_random_uuid(),payload);
   RAISE EXCEPTION 'stale handoff accepted';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM='登录任务已变化，请刷新后重试'; END;
 SELECT payload||jsonb_build_object('handoff_id',handoff_id) INTO payload FROM lite_authorizations WHERE id=jid;
 ASSERT lite_cancel_login(gen_random_uuid(),payload)=jid;
 ASSERT NOT lite_fail_login(jid,k.attempt,'network',k.trace,k.version,30);
 creds:='{"email":"cancel@example.invalid","chatgpt_account_id":"cancel-test","access_token":"new","refresh_token":"new-refresh"}';
 ASSERT lite_complete_relogin(jid,k.attempt,k.trace,creds,k.version,0)=0;
 ASSERT (SELECT reason='login_cancelled' FROM lite_authorizations WHERE id=jid);
 ASSERT (SELECT credentials->>'access_token'='old' FROM accounts WHERE id=aid);
 ASSERT (SELECT snapshot=confirmed FROM lite_current_access WHERE account_id=aid);

 ASSERT lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',aid))=jid;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT lite_fail_login(jid,k.attempt,'network',k.trace,k.version,30);
 ASSERT (SELECT retry_at>now() FROM lite_authorizations WHERE id=jid);
 SELECT jsonb_build_object('job_id',jid,'attempt',attempts,'updated_at',updated_at)
 INTO payload FROM lite_authorizations WHERE id=jid;
 ASSERT lite_cancel_login(gen_random_uuid(),payload)=jid;
 ASSERT NOT EXISTS(SELECT FROM lite_claim_login());

 -- 用户再次主动登录仍可完成，已经成功的任务不能被迟到的取消改回失败。
 ASSERT lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',aid))=jid;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT lite_complete_relogin(jid,k.attempt,k.trace,creds,k.version,0)=aid;
 ASSERT lite_cancel_login(gen_random_uuid(),payload)=jid;
 ASSERT (SELECT status='done' AND reason='verified' FROM lite_authorizations WHERE id=jid);
 ASSERT (SELECT status='active' AND credentials->>'access_token'='new' FROM accounts WHERE id=aid);

 oid:=lite_record_purchase(gen_random_uuid(),jsonb_build_object('shop','Cancel fixture','product','account',
   'currency','CNY','source_id','cancel-test','title','Test','quantity',1,'amount',101,'platform','manual',
   'fingerprints',jsonb_build_array(repeat('a',64)),'sealed',jsonb_build_array('encrypted-stock')));
 SELECT id INTO STRICT uid FROM lite_units WHERE order_id=oid;
 UPDATE lite_units SET label='cancel-stock@example.invalid' WHERE id=uid;
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(uid)))=1;
 SELECT * INTO STRICT k FROM lite_claim_login();
 inventory_job:=k.job_id;
 ASSERT lite_cancel_login(gen_random_uuid(),jsonb_build_object('job_id',inventory_job,'attempt',k.attempt))=inventory_job;
 ASSERT NOT lite_fail_login(inventory_job,k.attempt,'network',k.trace,k.version,30);
 BEGIN
   PERFORM lite_complete_inventory_login(inventory_job,k.attempt,k.trace,
     '{"email":"cancel-stock@example.invalid","chatgpt_account_id":"stock-test","access_token":"stock-new","refresh_token":"stock-refresh"}');
   RAISE EXCEPTION USING ERRCODE='XX000',MESSAGE='取消后仍创建了账号';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM<> '取消后仍创建了账号'; END;
 ASSERT NOT EXISTS(SELECT FROM accounts WHERE credentials->>'chatgpt_account_id'='stock-test');
 ASSERT NOT EXISTS(SELECT FROM lite_claim_login());
 BEGIN
   PERFORM lite_cancel_login(gen_random_uuid(),'{"job_id":9223372036854775807}');
   RAISE EXCEPTION USING ERRCODE='XX000',MESSAGE='缺失任务被接受';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM='登录任务不存在'; END;
END;
$$;
ROLLBACK;
