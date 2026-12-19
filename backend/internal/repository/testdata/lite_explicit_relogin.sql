-- Synthetic identities only. Run against an isolated database with no worker.
BEGIN;
DO $$
DECLARE
 p jsonb:=jsonb_build_object('shop','Explicit Login Test','product','account','currency','CNY',
   'source_id','explicit-login-test','title','Test','quantity',4,'amount',303,'platform','manual',
   'fingerprints',jsonb_build_array(repeat('a',64),repeat('b',64),repeat('c',64),repeat('d',64)),
   'sealed',jsonb_build_array('sealed-one','sealed-two','sealed-three','sealed-four'));
 oid bigint; units bigint[]; aid bigint; detached bigint; sourced bigint; jid bigint; original bigint;
 k record; old_token text; request uuid; creds jsonb; confirmed jsonb; before_units bigint;
BEGIN
 oid:=lite_record_purchase(gen_random_uuid(),p);
 SELECT array_agg(id ORDER BY ordinal) INTO units FROM lite_units WHERE order_id=oid;
 UPDATE lite_units SET label='explicit-'||ordinal||'@example.invalid' WHERE order_id=oid;
 INSERT INTO accounts(name,platform,type,credentials) VALUES('Held account','openai','oauth',
   '{"email":"explicit-1@example.invalid","chatgpt_account_id":"original","access_token":"old","refresh_token":"old-refresh"}') RETURNING id INTO aid;
 UPDATE lite_units SET account_id=aid,used_at=now() WHERE id=units[1];
 UPDATE accounts SET schedulable=false,disabled_at=now(),disable_reason='manual' WHERE id=aid;
 INSERT INTO lite_authorizations(account_id,status,reason,phase,automatic)
   VALUES(aid,'failed','phone_verification_required','login_failed',true) RETURNING id INTO jid;
 SELECT snapshot INTO STRICT confirmed FROM lite_current_access WHERE account_id=aid;
 ASSERT (SELECT status='error' AND NOT schedulable FROM accounts WHERE id=aid);
 -- The owner can explicitly retry a challenged account, including in a batch.
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[1],units[3])))=2;
 UPDATE lite_authorizations SET status='failed',reason='network' WHERE unit_id=units[3];
 UPDATE account_automation_config SET auto_relogin_enabled=false WHERE id=1;
 request:=gen_random_uuid();
 ASSERT lite_queue_account_login(request,jsonb_build_object('account_id',aid))=jid;
 ASSERT lite_queue_account_login(request,jsonb_build_object('account_id',aid))=jid;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid AND k.account_id=aid AND k.source_id=units[1];
 ASSERT (SELECT snapshot=confirmed FROM lite_current_access WHERE account_id=aid);
 ASSERT (SELECT status='error' AND NOT schedulable FROM accounts WHERE id=aid);
 BEGIN
   UPDATE accounts SET credentials=credentials||'{"access_token":"unverified"}',status='active',schedulable=true WHERE id=aid;
   RAISE EXCEPTION USING ERRCODE='XX000',MESSAGE='held token was replaced';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM LIKE '该账号需二验%'; END;
 -- Network failures keep the existing bounded retry without releasing the hold.
 ASSERT lite_fail_login(jid,k.attempt,'network',k.trace,k.version,30);
 ASSERT (SELECT status='login' AND reason='network' AND retry_at>now() AND verification_reason='phone_verification_required'
   FROM lite_authorizations WHERE id=jid);
 ASSERT EXISTS(SELECT FROM lite_current_access WHERE account_id=aid AND category='verification');
 ASSERT NOT EXISTS(SELECT FROM lite_claim_login());
 UPDATE lite_authorizations SET retry_at=now()-interval '1 second' WHERE id=jid;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT EXISTS(SELECT FROM lite_current_access WHERE account_id=aid AND category='verification');
 ASSERT lite_fail_login(jid,k.attempt,'phone_verification_required',k.trace,k.version,0);
 ASSERT NOT EXISTS(SELECT FROM lite_claim_login());
 ASSERT lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',aid))=jid;
 SELECT * INTO STRICT k FROM lite_claim_login();
 creds:='{"email":"explicit-1@example.invalid","chatgpt_account_id":"original","access_token":"new","refresh_token":"new-refresh"}';
 BEGIN
   PERFORM lite_complete_relogin(jid,k.attempt,k.trace,creds||'{"chatgpt_account_id":"someone-else"}',k.version,k.source_id);
   RAISE EXCEPTION USING ERRCODE='XX000',MESSAGE='accepted another identity';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM='登录身份与原账号不一致'; END;
 ASSERT lite_complete_relogin(jid,k.attempt,k.trace,creds,k.version,k.source_id)=aid;
 ASSERT NOT EXISTS(SELECT FROM lite_current_access WHERE account_id=aid);
 ASSERT (SELECT status='active' AND credentials->>'access_token'='new' AND NOT schedulable AND disable_reason='manual' FROM accounts WHERE id=aid);
 ASSERT (SELECT verification_reason='' AND verification_at IS NULL FROM lite_authorizations WHERE id=jid);
 -- A healthy account can also explicitly request a fresh login.
 original:=lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',aid));
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=original AND k.account_id=aid;
 ASSERT lite_complete_relogin(original,k.attempt,k.trace,creds||'{"access_token":"newer"}',k.version,k.source_id)=aid;

 -- Imported accounts need no fake procurement row to save login material.
 INSERT INTO accounts(name,platform,type,credentials) VALUES('Imported account','openai','oauth',
   '{"email":"imported@example.invalid","chatgpt_account_id":"imported","access_token":"imported-old"}') RETURNING id INTO detached;
 SELECT count(*) INTO before_units FROM lite_units;
 BEGIN
   PERFORM lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',detached));
   RAISE EXCEPTION USING ERRCODE='XX000',MESSAGE='queued without login material';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM='请先补充该账号的登录资料'; END;
 BEGIN
   PERFORM lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',detached,'items',
     jsonb_build_array(jsonb_build_object('email','other@example.invalid','fingerprint','detached','sealed','encrypted'))));
   RAISE EXCEPTION USING ERRCODE='XX000',MESSAGE='saved another email';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM='登录资料与原账号邮箱不一致'; END;
 jid:=lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',detached,'items',
   jsonb_build_array(jsonb_build_object('email','imported@example.invalid','fingerprint','detached','sealed','encrypted'))));
 ASSERT (SELECT count(*)=before_units FROM lite_units);
 ASSERT (lite_book_details()->'account_login_material'->>detached::text)::boolean;
 ASSERT position('encrypted' IN lite_book_details()::text)=0;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid AND k.source_id=0 AND k.order_id=0 AND k.email='imported@example.invalid' AND k.sealed='encrypted';
 creds:='{"email":"imported@example.invalid","chatgpt_account_id":"imported","access_token":"imported-new","refresh_token":"imported-refresh"}';
 ASSERT lite_complete_relogin(jid,k.attempt,k.trace,creds,k.version,0)=detached;
 ASSERT (SELECT name='Imported account' AND status='active' AND credentials->>'access_token'='imported-new' FROM accounts WHERE id=detached);
 -- Later automatic recovery can reuse that material when enabled.
 UPDATE account_automation_config SET auto_relogin_enabled=true WHERE id=1;
 UPDATE accounts SET status='error',error_message='HTTP 401 · 上游认证失败，请重新查询额度或重新授权' WHERE id=detached;
 SELECT id INTO STRICT jid FROM lite_authorizations WHERE account_id=detached AND status='renew';
 UPDATE lite_authorizations SET status='checking',attempts=1,phase='renew_start' WHERE id=jid;
 old_token:=encode(sha256(convert_to('imported-new','UTF8')),'hex');
 PERFORM lite_schedule_relogin(jid,1,old_token,gen_random_uuid()::text);
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid AND k.account_id=detached AND k.source_id=0;
 ASSERT lite_complete_relogin(jid,k.attempt,k.trace,creds||'{"access_token":"imported-recovered"}',k.version,0)=detached;

 -- A bound stock email can identify older records whose credentials lack it.
 INSERT INTO accounts(name,platform,type,credentials) VALUES('Legacy account','openai','oauth',
   '{"access_token":"legacy-old"}') RETURNING id INTO sourced;
 UPDATE lite_units SET account_id=sourced,used_at=now() WHERE id=units[4];
 jid:=lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',sourced,'items',
   jsonb_build_array(jsonb_build_object('email','explicit-4@example.invalid','fingerprint',repeat('e',64),'sealed','legacy-material'))));
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid AND k.source_id=units[4] AND k.email='explicit-4@example.invalid';
 creds:='{"email":"explicit-4@example.invalid","chatgpt_account_id":"legacy-id","access_token":"legacy-new","refresh_token":"legacy-refresh"}';
 ASSERT lite_complete_relogin(jid,k.attempt,k.trace,creds,k.version,k.source_id)=sourced;
 -- With an upstream ID, a descriptive inventory label need not be an email.
 UPDATE lite_units SET label='Legacy display name' WHERE id=units[4];
 UPDATE accounts SET credentials=credentials-'email' WHERE id=sourced;
 jid:=lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',sourced));
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.job_id=jid AND k.email='';
 ASSERT lite_complete_relogin(jid,k.attempt,k.trace,creds,k.version,k.source_id)=sourced;
 -- Linking an imported account to stock keeps its saved material usable in bulk.
 UPDATE lite_units SET account_id=detached,label='imported@example.invalid' WHERE id=units[4];
 DELETE FROM lite_delivery_items WHERE unit_id=units[4];
 UPDATE accounts SET status='error',error_message='HTTP 401 · 上游认证失败，请重新查询额度或重新授权' WHERE id=detached;
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[4])))=1;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.account_id=detached AND k.source_id=units[4] AND k.sealed='encrypted';
 creds:='{"email":"imported@example.invalid","chatgpt_account_id":"imported","access_token":"linked-recovered","refresh_token":"imported-refresh"}';
 ASSERT lite_complete_relogin(k.job_id,k.attempt,k.trace,creds,k.version,k.source_id)=detached;

 -- A successful first login clears the persisted challenge on its stock task.
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[3])))=1;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.source_id=units[3];
 ASSERT lite_fail_login(k.job_id,k.attempt,'phone_verification_required',k.trace,k.version,0);
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[3])))=1;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT lite_complete_inventory_login(k.job_id,k.attempt,k.trace,
   '{"email":"explicit-3@example.invalid","chatgpt_account_id":"first-login","access_token":"first-token","refresh_token":"first-refresh"}')>0;
 ASSERT (SELECT status='done' AND verification_reason='' AND verification_at IS NULL FROM lite_authorizations WHERE id=k.job_id);
 ASSERT NOT EXISTS(SELECT FROM lite_current_access WHERE unit_id=units[3]);

 -- A first login that stopped at verification can be explicitly retried.
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[2])))=1;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT k.source_id=units[2];
 ASSERT lite_fail_login(k.job_id,k.attempt,'email_verification_required',k.trace,k.version,0);
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[2])))=1;
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[2])))=0;
 SELECT * INTO STRICT k FROM lite_claim_login();
 ASSERT EXISTS(SELECT FROM lite_current_access WHERE unit_id=units[2] AND category='verification');
 ASSERT lite_fail_login(k.job_id,k.attempt,'account_deactivated',k.trace,k.version,0);
 ASSERT EXISTS(SELECT FROM lite_current_access WHERE unit_id=units[2] AND category='deleted');
 ASSERT lite_queue_inventory_login(gen_random_uuid(),jsonb_build_object('unit_ids',jsonb_build_array(units[2])))=0;
 PERFORM lite_save_deleted_account(aid,'renew');
 BEGIN
   PERFORM lite_queue_account_login(gen_random_uuid(),jsonb_build_object('account_id',aid));
   RAISE EXCEPTION USING ERRCODE='XX000',MESSAGE='queued banned account';
 EXCEPTION WHEN raise_exception THEN ASSERT SQLERRM='已封禁账号不能重新登录'; END;
 RAISE NOTICE 'Explicit relogin, persistent verification holds, identity checks, imported material and first-login retry passed';
END;
$$;
ROLLBACK;
