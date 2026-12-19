-- 只用合成资料验证首次登录、取消、重试和复用已有账号，结束后回滚。
BEGIN;
DO $$
DECLARE request uuid:=gen_random_uuid(); payload jsonb; jid bigint; aid bigint; old_job bigint; oid bigint; uid bigint;
 k record; creds jsonb; before_accounts bigint; before_orders bigint; other bigint;
BEGIN
 SELECT count(*) INTO before_accounts FROM accounts;
 SELECT count(*) INTO before_orders FROM lite_orders;
 UPDATE account_automation_config SET auto_relogin_enabled=false,training_enabled=false WHERE id=1;
 payload:=jsonb_build_object('name','直接添加','items',jsonb_build_array(jsonb_build_object(
   'email','Direct@example.invalid','fingerprint',repeat('d',64),'sealed','encrypted-direct')));
 jid:=lite_queue_new_account_login(request,payload);
 ASSERT lite_queue_new_account_login(request,payload)=jid;
 ASSERT lite_queue_new_account_login(gen_random_uuid(),payload)=jid;
 ASSERT (SELECT count(*)=before_accounts FROM accounts);
 ASSERT (SELECT count(*)=before_orders FROM lite_orders);
 ASSERT (SELECT account_id IS NULL AND unit_id IS NULL AND status='login' AND NOT automatic
   FROM lite_authorizations WHERE id=jid);
 ASSERT lite_book_details()->'jobs' @> jsonb_build_array(jsonb_build_object('id',jid,'status','login'));
 ASSERT lite_book_details()::text NOT LIKE '%encrypted-direct%';
 BEGIN
   PERFORM lite_queue_new_account_login(request,payload||'{"name":"改名"}');
   RAISE EXCEPTION '错误地接受了同编号不同内容';
 EXCEPTION WHEN raise_exception THEN
   IF SQLERRM='错误地接受了同编号不同内容' THEN RAISE; END IF;
 END;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid AND k.account_id=0 AND k.source_id=0 AND k.order_id=0
   AND k.email='direct@example.invalid' AND k.sealed='encrypted-direct';
 creds:='{"email":"direct@example.invalid","chatgpt_account_id":"direct-new-id","access_token":"new-access","refresh_token":"new-refresh"}';
 BEGIN
   PERFORM lite_complete_new_account_login(jid,k.attempt,k.trace,creds||'{"email":"wrong@example.invalid"}');
   RAISE EXCEPTION '错误地接受了不一致身份';
 EXCEPTION WHEN raise_exception THEN
   IF SQLERRM='错误地接受了不一致身份' THEN RAISE; END IF;
 END;
 ASSERT (SELECT count(*)=before_accounts FROM accounts);
 ASSERT lite_fail_login(jid,k.attempt,'network',k.trace,k.version,30);
 ASSERT (SELECT retry_at>now() AND retry_count=1 FROM lite_authorizations WHERE id=jid);
 ASSERT lite_cancel_login(gen_random_uuid(),jsonb_build_object('job_id',jid,'attempt',k.attempt,
   'updated_at',(SELECT updated_at FROM lite_authorizations WHERE id=jid)))=jid;
 ASSERT NOT EXISTS(SELECT FROM lite_claim_login());
 ASSERT lite_complete_new_account_login(jid,k.attempt,k.trace,creds)=0;
 ASSERT (SELECT count(*)=before_accounts FROM accounts);

 -- 取消后由用户再次发起，才继续首次登录。
 ASSERT lite_queue_new_account_login(gen_random_uuid(),payload)=jid;
 SELECT * INTO STRICT k FROM lite_claim_login();
 aid:=lite_complete_new_account_login(jid,k.attempt,k.trace,creds);
 ASSERT aid>0;
 ASSERT (SELECT name='直接添加' AND status='active' AND extra->>'concurrency_mode'='auto'
   AND extra->'training_allowed'='false'::jsonb FROM accounts WHERE id=aid);
 ASSERT (SELECT account_id=aid AND status='done' FROM lite_authorizations WHERE id=jid);
 ASSERT (SELECT email='direct@example.invalid' AND sealed='encrypted-direct' FROM lite_account_login_materials WHERE account_id=aid);
 ASSERT NOT EXISTS(SELECT FROM lite_new_account_logins WHERE job_id=jid);
 ASSERT lite_complete_new_account_login(jid,k.attempt,k.trace,creds)=0;
 ASSERT (SELECT count(*)=before_accounts+1 FROM accounts);
 ASSERT (SELECT count(*)=before_orders FROM lite_orders);

 -- 已有同一上游身份时更新原账号，原名称和手动暂停保持不变。
 UPDATE accounts SET schedulable=false WHERE id=aid;
 INSERT INTO lite_authorizations(account_id,status,reason,phase,automatic)
   VALUES(aid,'failed','phone_verification_required','login_failed',true) RETURNING id INTO old_job;
 ASSERT EXISTS(SELECT FROM lite_current_access WHERE account_id=aid AND category='verification');
 payload:=jsonb_set(payload,'{items,0,sealed}','"updated-encrypted"');
 payload:=jsonb_set(payload,'{items,0,fingerprint}',to_jsonb(repeat('e',64)));
 jid:=lite_queue_new_account_login(gen_random_uuid(),payload||'{"name":"新名称"}');
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid;
 ASSERT lite_complete_new_account_login(jid,k.attempt,k.trace,creds||'{"access_token":"renewed-access"}')=aid;
 ASSERT (SELECT count(*)=before_accounts+1 FROM accounts);
 ASSERT (SELECT name='直接添加' AND NOT schedulable AND status='active'
   AND credentials->>'access_token'='renewed-access' FROM accounts WHERE id=aid);
 ASSERT (SELECT status='done' AND phase='login_complete' AND verification_reason='' FROM lite_authorizations WHERE id=old_job);
 ASSERT NOT EXISTS(SELECT FROM lite_current_access WHERE account_id=aid);
 ASSERT (SELECT sealed='updated-encrypted' FROM lite_account_login_materials WHERE account_id=aid);

 -- 已关联采购的账号仍保留原来源，新资料写回同一份库存。
 oid:=lite_record_purchase(gen_random_uuid(),jsonb_build_object('shop','Direct login fixture','product','account',
   'currency','CNY','source_id','direct-source-test','title','Test','quantity',1,'amount',101,'platform','manual',
   'fingerprints',jsonb_build_array(repeat('b',64)),'sealed',jsonb_build_array('original-stock-material')));
 SELECT id INTO STRICT uid FROM lite_units WHERE order_id=oid;
 UPDATE lite_units SET label='direct@example.invalid' WHERE id=uid;
 PERFORM lite_inventory('bind',jsonb_build_object('unit_id',uid,'account_id',aid));
 jid:=lite_queue_new_account_login(gen_random_uuid(),payload);
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT lite_complete_new_account_login(jid,k.attempt,k.trace,creds)=aid;
 ASSERT (SELECT account_id=aid AND order_id=oid AND used_at IS NOT NULL FROM lite_units WHERE id=uid);
 ASSERT (SELECT sealed='updated-encrypted' FROM lite_delivery_items WHERE unit_id=uid);
 ASSERT NOT EXISTS(SELECT FROM lite_account_login_materials WHERE account_id=aid);

 -- 同一邮箱也可创建上游身份不同的账号。
 jid:=lite_queue_new_account_login(gen_random_uuid(),payload);
 SELECT * INTO STRICT k FROM lite_claim_login();
 other:=lite_complete_new_account_login(jid,k.attempt,k.trace,creds||'{"chatgpt_account_id":"other-direct-id"}');
 ASSERT other<>aid AND other>0;
 ASSERT (SELECT count(*)=before_accounts+2 FROM accounts);
END;
$$;
ROLLBACK;
