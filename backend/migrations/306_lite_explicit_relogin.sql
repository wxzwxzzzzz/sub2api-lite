-- Keep a verification hold throughout an explicitly requested login attempt.
-- Progress updates and failed retries must not make the old token usable.
ALTER TABLE lite_authorizations
 ADD COLUMN verification_reason text NOT NULL DEFAULT ''
   CHECK (verification_reason IN ('','email_verification_required','phone_verification_required')),
 ADD COLUMN verification_at timestamptz;

UPDATE lite_authorizations j SET verification_reason=c.snapshot->>'reason',
 verification_at=(c.snapshot->>'confirmed_at')::timestamptz
 FROM lite_current_access c WHERE c.job_id=j.id AND c.category='verification';

DROP TRIGGER lite_keep_verification_job ON lite_authorizations;
CREATE OR REPLACE FUNCTION lite_keep_verification_job() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.status='skipped' AND NEW.reason IN ('account_deleted','account_deactivated')
    AND (NEW.account_id IS NULL OR EXISTS(SELECT FROM lite_upstream_deletions WHERE account_id=NEW.account_id)) THEN
   NEW.verification_reason:=''; NEW.verification_at:=NULL;
   RETURN NEW;
 END IF;
 IF TG_OP='UPDATE' AND OLD.verification_reason<>'' THEN
   IF NEW.status='done' AND
      (NEW.reason='verified' AND NEW.phase='login_complete' AND NEW.account_id IS NOT DISTINCT FROM OLD.account_id
       OR OLD.account_id IS NULL AND NEW.account_id IS NOT NULL) THEN
     NEW.verification_reason:=''; NEW.verification_at:=NULL;
     RETURN NEW;
   END IF;
   NEW.verification_reason:=OLD.verification_reason;
   NEW.verification_at:=OLD.verification_at;
   IF OLD.account_id IS NOT NULL
      AND EXISTS (SELECT FROM lite_current_access c WHERE c.job_id=OLD.id AND c.category='verification')
      AND EXISTS (SELECT FROM accounts a WHERE a.id=OLD.account_id AND a.deleted_at IS NULL)
      AND NOT EXISTS (SELECT FROM lite_upstream_deletions d WHERE d.account_id=OLD.account_id) THEN
     IF NEW.account_id IS DISTINCT FROM OLD.account_id OR NEW.status NOT IN ('failed','login','checking')
        OR NEW.status IN ('login','checking') AND NEW.automatic
        OR OLD.status='failed' AND NEW.status='login'
          AND current_setting('lite.explicit_login',true) IS DISTINCT FROM OLD.id::text THEN
       RAISE EXCEPTION '该账号需二验，请主动重新登录';
     END IF;
   END IF;
 END IF;
 IF NEW.status NOT IN ('done','skipped') AND NEW.reason IN ('email_verification_required','phone_verification_required') THEN
   NEW.verification_reason:=NEW.reason;
   NEW.verification_at:=coalesce(NEW.verification_at,(SELECT min(e.occurred_at) FROM lite_activity e
     WHERE e.job_id=NEW.id AND e.step='login_failed' AND e.reason=NEW.reason),NEW.updated_at);
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER lite_keep_verification_job BEFORE INSERT OR UPDATE OF status,reason,account_id,verification_reason,verification_at
 ON lite_authorizations FOR EACH ROW EXECUTE FUNCTION lite_keep_verification_job();

CREATE OR REPLACE FUNCTION lite_keep_verification() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS (SELECT FROM lite_current_access c WHERE c.account_id=OLD.id AND c.category='verification') THEN
   IF NEW.credentials IS DISTINCT FROM OLD.credentials THEN
     RAISE EXCEPTION '该账号需二验，请主动重新登录';
   END IF;
   NEW.status:='error';
   NEW.schedulable:=false;
   IF coalesce(NEW.error_message,'')='' THEN NEW.error_message:=OLD.error_message; END IF;
 END IF;
 RETURN NEW;
END;
$$;

CREATE OR REPLACE VIEW lite_current_access AS
 WITH latest AS (
   SELECT DISTINCT ON (coalesce(j.account_id,-j.unit_id)) j.*,
     coalesce(nullif(j.verification_reason,''),j.reason) AS issue_reason
     FROM lite_authorizations j WHERE j.account_id IS NOT NULL OR j.unit_id IS NOT NULL
     ORDER BY coalesce(j.account_id,-j.unit_id),j.updated_at DESC,j.id DESC
 ), issues AS (
   SELECT j.*,coalesce(j.verification_at,(SELECT min(e.occurred_at) FROM lite_activity e
      WHERE e.job_id=j.id AND e.step='login_failed' AND e.reason=j.issue_reason),j.updated_at) AS confirmed_at,
     CASE WHEN j.issue_reason IN ('account_deleted','account_deactivated') THEN 'deleted' ELSE 'verification' END AS category
   FROM latest j WHERE j.status<>'done'
     AND (j.issue_reason IN ('account_deleted','account_deactivated') OR
       (j.status<>'skipped' AND j.issue_reason IN ('email_verification_required','phone_verification_required')))
     AND NOT EXISTS (SELECT FROM lite_upstream_deletions d WHERE d.account_id=j.account_id)
 )
 SELECT j.id AS job_id,j.account_id,j.unit_id,j.proposed_name,j.category,
   jsonb_strip_nulls(jsonb_build_object('confirmed_at',j.confirmed_at,'reason',j.issue_reason,
     'source',CASE WHEN j.unit_id IS NULL THEN 'renew' ELSE 'login' END,
     'five_used',r.five_used,'five_at',r.five_at,'five_reset',r.five_reset,
     'seven_used',r.seven_used,'seven_at',r.seven_at,'seven_reset',r.seven_reset)) AS snapshot
 FROM issues j LEFT JOIN LATERAL (
   WITH readings AS MATERIALIZED (
     SELECT observed_at,five_used,seven_used,five_reset,seven_reset FROM lite_quota_samples
       WHERE account_id=j.account_id AND observed_at<=j.confirmed_at
     UNION ALL
     SELECT lite_observed_time(extra->>'codex_usage_updated_at'),
       lite_used_percent(extra->>'codex_5h_used_percent'),lite_used_percent(extra->>'codex_7d_used_percent'),
       lite_observed_time(extra->>'codex_5h_reset_at'),lite_observed_time(extra->>'codex_7d_reset_at')
       FROM accounts WHERE id=j.account_id AND lite_observed_time(extra->>'codex_usage_updated_at')<=j.confirmed_at
   )
   SELECT f.five_used,f.observed_at AS five_at,f.five_reset,s.seven_used,s.observed_at AS seven_at,s.seven_reset
     FROM (SELECT * FROM readings WHERE five_used BETWEEN 0 AND 100 ORDER BY observed_at DESC LIMIT 1) f
     FULL JOIN (SELECT * FROM readings WHERE seven_used BETWEEN 0 AND 100 ORDER BY observed_at DESC LIMIT 1) s ON true
 ) r ON true
 UNION ALL
 SELECT NULL::bigint,d.account_id,NULL::bigint,NULL::text,'deleted',d.snapshot FROM lite_upstream_deletions d;

-- Imported accounts can use the same worker without inventing a purchase.
-- Only encrypted login material is stored. The UI receives presence flags.
CREATE TABLE lite_account_login_materials (
 account_id bigint PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
 email text NOT NULL, fingerprint text NOT NULL, sealed text NOT NULL
);
ALTER FUNCTION lite_book_details() RENAME TO lite_book_details_before_relogin;
CREATE FUNCTION lite_book_details() RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT lite_book_details_before_relogin() || jsonb_build_object('account_login_material',
   coalesce((SELECT jsonb_object_agg(m.account_id,true) FROM lite_account_login_materials m
     JOIN accounts a ON a.id=m.account_id WHERE a.deleted_at IS NULL),'{}'::jsonb))
$$;

CREATE FUNCTION lite_queue_account_login(request uuid,p jsonb) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE a accounts; j lite_authorizations; uid bigint; material jsonb;
 hold_reason text; hold_at timestamptz; mail text;
 fp bytea:=sha256(convert_to(jsonb_build_object('account_id',p->'account_id',
   'fingerprint',p->'items'->0->>'fingerprint')::text,'UTF8')); old lite_operations;
BEGIN
 PERFORM set_config('lite.trace_id',request::text,true);
 INSERT INTO lite_operations(request_id,action,fingerprint) VALUES(request,'relogin',fp) ON CONFLICT DO NOTHING;
 IF NOT FOUND THEN
   SELECT * INTO STRICT old FROM lite_operations WHERE request_id=request;
   IF old.action<>'relogin' OR old.fingerprint<>fp THEN RAISE EXCEPTION '请求编号已被其他操作使用'; END IF;
   RETURN old.result;
 END IF;
 SELECT * INTO a FROM accounts WHERE id=(p->>'account_id')::bigint AND deleted_at IS NULL
   AND platform='openai' AND type='oauth' AND parent_account_id IS NULL FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION '请选择当前账号池中的 OpenAI 账号'; END IF;
 IF EXISTS (SELECT FROM lite_current_access WHERE account_id=a.id AND category='deleted') THEN
   RAISE EXCEPTION '已封禁账号不能重新登录';
 END IF;
 SELECT * INTO j FROM lite_authorizations WHERE account_id=a.id AND unit_id IS NULL
   AND status NOT IN ('done','skipped') FOR UPDATE;
 IF FOUND AND j.status='checking' OR j.status='login' AND NOT j.automatic THEN
   UPDATE lite_operations SET result=j.id WHERE request_id=request;
   RETURN j.id;
 END IF;
 SELECT snapshot->>'reason',(snapshot->>'confirmed_at')::timestamptz INTO hold_reason,hold_at
   FROM lite_current_access WHERE account_id=a.id AND category='verification';
 SELECT s.id INTO uid FROM lite_stock s WHERE s.account_id=a.id AND s.product='account'
   AND s.state='used' AND s.void_at IS NULL ORDER BY s.id LIMIT 1;
 material:=p->'items'->0;
 mail:=lower(btrim(coalesce(nullif(a.credentials->>'email',''),nullif(a.extra->>'email_address',''),nullif(a.extra->>'email',''),
   (SELECT label FROM lite_stock WHERE id=uid AND position('@' IN label)>0),'')));
 IF material IS NOT NULL THEN
   IF coalesce(material->>'sealed','')='' OR coalesce(material->>'email','')=''
      OR mail<>'' AND mail<>lower(btrim(material->>'email')) THEN
     RAISE EXCEPTION '登录资料与原账号邮箱不一致';
   END IF;
   IF mail='' AND coalesce(a.credentials->>'chatgpt_account_id','')='' THEN
     RAISE EXCEPTION '原账号缺少身份信息，无法核对登录结果';
   END IF;
   IF uid IS NOT NULL THEN
     IF EXISTS (SELECT FROM lite_authorizations WHERE unit_id=uid AND status IN ('login','checking')) THEN
       RAISE EXCEPTION '账号正在登录，请完成后再修改资料';
     END IF;
     INSERT INTO lite_delivery_items(unit_id,fingerprint,sealed)
       VALUES(uid,material->>'fingerprint',material->>'sealed') ON CONFLICT(unit_id)
       DO UPDATE SET fingerprint=excluded.fingerprint,sealed=excluded.sealed;
     DELETE FROM lite_account_login_materials WHERE account_id=a.id;
   ELSE
     INSERT INTO lite_account_login_materials(account_id,email,fingerprint,sealed)
       VALUES(a.id,material->>'email',material->>'fingerprint',material->>'sealed') ON CONFLICT(account_id)
       DO UPDATE SET email=excluded.email,fingerprint=excluded.fingerprint,sealed=excluded.sealed;
   END IF;
 END IF;
 IF NOT EXISTS (SELECT FROM lite_delivery_items WHERE unit_id=uid AND nullif(sealed,'') IS NOT NULL)
    AND NOT EXISTS (SELECT FROM lite_account_login_materials WHERE account_id=a.id) THEN
   RAISE EXCEPTION '请先补充该账号的登录资料';
 END IF;
 IF j.id IS NULL THEN
   INSERT INTO lite_authorizations(account_id,proposed_name,status,reason,verification_at,batch_id)
     VALUES(a.id,a.name,'waiting',coalesce(hold_reason,''),hold_at,request) RETURNING * INTO j;
 END IF;
 PERFORM set_config('lite.explicit_login',j.id::text,true);
 UPDATE lite_authorizations SET status='login',phase='login_queued',reason=coalesce(hold_reason,''),
   retry_at=NULL,retry_count=0,lease_until=NULL,automatic=false,batch_id=request,updated_at=now() WHERE id=j.id;
 PERFORM set_config('lite.explicit_login','',true);
 UPDATE lite_operations SET result=j.id WHERE request_id=request;
 INSERT INTO lite_activity(scope,step,outcome,account_id,job_id,info)
   VALUES('authorization','relogin','ok',a.id,j.id,jsonb_build_object('unit_id',uid));
 RETURN j.id;
END;
$$;

CREATE OR REPLACE FUNCTION lite_queue_inventory_login(request uuid,p jsonb) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE ids bigint[]; uid bigint; n bigint:=0; j lite_authorizations; u lite_stock; a accounts;
 fp bytea:=sha256(convert_to(p::text,'UTF8')); old lite_operations; material boolean;
 hold_reason text; hold_at timestamptz;
BEGIN
 PERFORM set_config('lite.trace_id',request::text,true);
 INSERT INTO lite_operations(request_id,action,fingerprint) VALUES(request,'login',fp) ON CONFLICT DO NOTHING;
 IF NOT FOUND THEN
   SELECT * INTO STRICT old FROM lite_operations WHERE request_id=request;
   IF old.action<>'login' OR old.fingerprint<>fp THEN RAISE EXCEPTION '请求编号已被其他操作使用'; END IF;
   RETURN old.result;
 END IF;
 SELECT array_agg(DISTINCT v::bigint ORDER BY v::bigint) INTO ids FROM jsonb_array_elements_text(p->'unit_ids') v;
 IF coalesce(cardinality(ids),0) NOT BETWEEN 1 AND 10000 THEN RAISE EXCEPTION '请选择待登录账号'; END IF;
 FOREACH uid IN ARRAY ids LOOP
   SELECT * INTO u FROM lite_stock WHERE id=uid AND product='account' AND void_at IS NULL;
   IF NOT FOUND OR u.state NOT IN ('ready','reserved','used') THEN CONTINUE; END IF;
   IF EXISTS(SELECT FROM lite_current_access WHERE (account_id=u.account_id OR unit_id=uid)
      AND category='deleted') THEN CONTINUE; END IF;
   SELECT snapshot->>'reason',(snapshot->>'confirmed_at')::timestamptz INTO hold_reason,hold_at
     FROM lite_current_access WHERE (account_id=u.account_id OR unit_id=uid) AND category='verification' LIMIT 1;
   material:=EXISTS(SELECT FROM lite_delivery_items WHERE unit_id=uid AND nullif(sealed,'') IS NOT NULL)
     OR EXISTS(SELECT FROM lite_account_login_materials WHERE account_id=u.account_id);
   IF u.account_id IS NOT NULL THEN
     SELECT * INTO a FROM accounts WHERE id=u.account_id AND deleted_at IS NULL AND platform='openai'
       AND type='oauth' AND parent_account_id IS NULL FOR UPDATE;
     IF NOT FOUND OR a.status<>'error' THEN CONTINUE; END IF;
     SELECT * INTO j FROM lite_authorizations WHERE account_id=a.id AND unit_id IS NULL
       AND status NOT IN ('done','skipped') FOR UPDATE;
     IF FOUND AND j.status IN ('login','checking','renew','verify') AND (NOT j.automatic OR j.status='checking') THEN CONTINUE; END IF;
     IF j.id IS NULL THEN
       INSERT INTO lite_authorizations(account_id,proposed_name,status,reason,verification_at,batch_id)
         VALUES(a.id,a.name,'waiting',coalesce(hold_reason,''),hold_at,request) RETURNING * INTO j;
     END IF;
   ELSE
     PERFORM id FROM lite_units WHERE id=uid AND used_at IS NULL AND void_at IS NULL FOR UPDATE;
     IF NOT FOUND THEN CONTINUE; END IF;
     SELECT * INTO j FROM lite_authorizations WHERE unit_id=uid AND status NOT IN ('done','skipped') FOR UPDATE;
     IF FOUND AND j.status IN ('login','checking') THEN CONTINUE; END IF;
     IF j.id IS NULL THEN
       UPDATE lite_units SET reserved_at=now() WHERE id=uid;
       INSERT INTO lite_authorizations(unit_id,proposed_name,status,batch_id)
         VALUES(uid,coalesce(nullif(u.suggested_name,''),concat(u.shop,'-',u.order_id,'-',u.ordinal)),'waiting',request)
         RETURNING * INTO j;
     END IF;
   END IF;
   PERFORM set_config('lite.explicit_login',j.id::text,true);
   UPDATE lite_authorizations SET status=CASE WHEN material THEN 'login' ELSE 'failed' END,
     reason=coalesce(hold_reason,CASE WHEN material THEN '' ELSE 'login_credentials_missing' END),
     phase=CASE WHEN material THEN 'login_queued' ELSE 'login_failed' END,
     retry_at=NULL,retry_count=0,lease_until=NULL,automatic=false,batch_id=request,updated_at=now() WHERE id=j.id;
   PERFORM set_config('lite.explicit_login','',true);
   n:=n+material::int;
 END LOOP;
 UPDATE lite_operations SET result=n WHERE request_id=request;
 INSERT INTO lite_activity(scope,step,outcome,info)
   VALUES('authorization','login','ok',jsonb_build_object('count',n,'selected',cardinality(ids),'skipped',cardinality(ids)-n));
 RETURN n;
END;
$$;

CREATE OR REPLACE FUNCTION lite_claim_login() RETURNS TABLE(
 job_id bigint,source_id bigint,order_id bigint,account_id bigint,attempt integer,retries integer,
 trace text,email text,proposed_name text,sealed text,version text) LANGUAGE plpgsql AS $$
BEGIN
 UPDATE lite_authorizations j SET status=CASE WHEN a.status='active' THEN 'done' ELSE 'skipped' END,
   reason=CASE WHEN a.status='active' THEN 'verified' ELSE 'removed' END,
   updated_at=now(),lease_until=NULL,retry_at=NULL
 FROM accounts a WHERE j.account_id=a.id AND j.unit_id IS NULL
   AND (j.status='login' OR j.status='checking' AND j.phase LIKE 'login_%' AND j.lease_until<now())
   AND (a.deleted_at IS NOT NULL OR a.status='active' AND j.automatic
     OR EXISTS(SELECT FROM lite_upstream_deletions d WHERE d.account_id=a.id));
 UPDATE lite_authorizations j SET status='failed',reason='login_credentials_missing',phase='login_failed',
   updated_at=now(),lease_until=NULL,retry_at=NULL
 WHERE (j.status='login' OR j.status='checking' AND j.phase LIKE 'login_%' AND j.lease_until<now())
   AND NOT EXISTS(SELECT FROM lite_stock s JOIN lite_delivery_items d ON d.unit_id=s.id
      WHERE s.product='account' AND s.void_at IS NULL AND nullif(d.sealed,'') IS NOT NULL
        AND (j.unit_id=s.id AND j.account_id IS NULL AND s.state='reserved'
          OR j.unit_id IS NULL AND j.account_id=s.account_id AND s.state='used'))
   AND NOT EXISTS(SELECT FROM lite_account_login_materials m JOIN accounts a ON a.id=m.account_id
      WHERE j.unit_id IS NULL AND j.account_id=m.account_id AND a.deleted_at IS NULL);
 RETURN QUERY
 WITH next AS (
   SELECT j.id,coalesce(s.id,0) AS uid,coalesce(s.order_id,0) AS oid,
     CASE WHEN j.account_id IS NULL THEN s.label ELSE coalesce(nullif(a.credentials->>'email',''),
       nullif(a.extra->>'email_address',''),nullif(a.extra->>'email',''),m.email,
       CASE WHEN position('@' IN s.label)>0 THEN s.label ELSE '' END) END AS mail,
     coalesce(nullif(d.sealed,''),m.sealed) AS material,gen_random_uuid()::text AS trace,
     CASE WHEN j.account_id IS NULL THEN '' ELSE
       encode(sha256(convert_to(coalesce(a.credentials->>'access_token',''),'UTF8')),'hex') END AS version
   FROM lite_authorizations j LEFT JOIN accounts a ON a.id=j.account_id AND a.deleted_at IS NULL
   LEFT JOIN LATERAL (
     SELECT u.* FROM lite_stock u WHERE u.product='account' AND u.void_at IS NULL
       AND (j.unit_id=u.id AND j.account_id IS NULL AND u.state='reserved'
         OR j.unit_id IS NULL AND j.account_id=u.account_id AND u.state='used' AND a.id IS NOT NULL)
     ORDER BY u.id LIMIT 1
   ) s ON true LEFT JOIN lite_delivery_items d ON d.unit_id=s.id
   LEFT JOIN lite_account_login_materials m ON m.account_id=a.id AND j.unit_id IS NULL
   WHERE coalesce(nullif(d.sealed,''),m.sealed) IS NOT NULL
     AND (NOT j.automatic OR (SELECT auto_relogin_enabled FROM account_automation_config WHERE id=1))
     AND (j.status='login' AND (j.retry_at IS NULL OR j.retry_at<=now())
       OR j.status='checking' AND j.phase LIKE 'login_%' AND j.lease_until<now())
   ORDER BY j.updated_at,j.id LIMIT 1 FOR UPDATE OF j SKIP LOCKED
 ), claimed AS (
   UPDATE lite_authorizations j SET status='checking',attempts=j.attempts+1,phase='login_start',
     updated_at=now(),retry_at=NULL,lease_until=now()+interval '3 minutes'
   FROM next n WHERE n.id=j.id AND set_config('lite.trace_id',n.trace,true) IS NOT NULL
   RETURNING j.id,n.uid,n.oid,coalesce(j.account_id,0),j.attempts,j.retry_count,
     n.trace,n.mail,j.proposed_name,n.material,n.version
 ) SELECT * FROM claimed;
END;
$$;

CREATE OR REPLACE FUNCTION lite_complete_relogin(jid bigint,attempt integer,trace text,creds jsonb,expected text,uid bigint)
 RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE a accounts; j lite_authorizations; u lite_units;
 mail text:=btrim(creds->>'email'); upstream text:=creds->>'chatgpt_account_id'; old_mail text;
BEGIN
 PERFORM set_config('lite.trace_id',trace,true);
 SELECT * INTO a FROM accounts WHERE id=(SELECT account_id FROM lite_authorizations WHERE id=jid)
   AND deleted_at IS NULL AND platform='openai' AND type='oauth' AND parent_account_id IS NULL FOR UPDATE;
 SELECT * INTO j FROM lite_authorizations WHERE id=jid AND attempts=attempt AND status='checking'
   AND unit_id IS NULL FOR UPDATE;
 IF NOT FOUND THEN RETURN 0; END IF;
 IF a.id IS NULL OR EXISTS(SELECT FROM lite_upstream_deletions WHERE account_id=a.id) THEN
   UPDATE lite_authorizations SET status='skipped',reason='removed',lease_until=NULL,retry_at=NULL,updated_at=now() WHERE id=jid;
   RETURN 0;
 END IF;
 IF encode(sha256(convert_to(coalesce(a.credentials->>'access_token',''),'UTF8')),'hex')<>expected THEN
   IF j.verification_reason<>'' THEN RETURN 0; END IF;
   UPDATE lite_authorizations SET status='verify',reason='changed',phase='',lease_until=NULL,retry_at=NULL,updated_at=now() WHERE id=jid;
   RETURN 0;
 END IF;
 IF uid>0 THEN
   SELECT * INTO u FROM lite_units WHERE id=uid AND account_id=a.id AND used_at IS NOT NULL AND void_at IS NULL
     AND order_id IN(SELECT id FROM lite_orders WHERE product='account') FOR UPDATE;
   IF NOT FOUND THEN RAISE EXCEPTION '库存来源已变化'; END IF;
 END IF;
 old_mail:=coalesce(nullif(a.credentials->>'email',''),nullif(a.extra->>'email_address',''),nullif(a.extra->>'email',''),
   CASE WHEN position('@' IN u.label)>0 THEN u.label END,'');
 IF coalesce(mail,'')='' OR coalesce(upstream,'')='' OR coalesce(creds->>'access_token','')=''
   OR coalesce(creds->>'refresh_token','')=''
   OR uid>0 AND position('@' IN u.label)>0 AND lower(btrim(u.label))<>lower(mail)
   OR old_mail<>'' AND lower(btrim(old_mail))<>lower(mail)
   OR old_mail='' AND coalesce(a.credentials->>'chatgpt_account_id','')=''
   OR nullif(a.credentials->>'chatgpt_account_id','') IS NOT NULL AND a.credentials->>'chatgpt_account_id'<>upstream THEN
   RAISE EXCEPTION '登录身份与原账号不一致';
 END IF;
 UPDATE lite_authorizations SET status='done',reason='verified',phase='login_complete',
   updated_at=now(),lease_until=NULL,retry_at=NULL,retry_count=0 WHERE id=jid;
 UPDATE accounts SET credentials=credentials||creds,status='active',error_message='',updated_at=now() WHERE id=a.id;
 INSERT INTO lite_account_events(account_id,kind,source,after_value,detail)
   VALUES(a.id,'reauth','system','done',jsonb_strip_nulls(jsonb_build_object('job_id',jid,'unit_id',u.id,'order_id',u.order_id)));
 INSERT INTO scheduler_outbox(event_type,account_id) VALUES('account_changed',a.id);
 RETURN a.id;
END;
$$;

-- Recovery can reuse material entered for an account with no purchase source.
CREATE OR REPLACE FUNCTION lite_schedule_relogin(jid bigint,attempt integer,expected text,trace text)
 RETURNS void LANGUAGE plpgsql AS $$
DECLARE a accounts; j lite_authorizations; material boolean;
BEGIN
 PERFORM set_config('lite.trace_id',trace,true);
 SELECT * INTO a FROM accounts WHERE id=(SELECT account_id FROM lite_authorizations WHERE id=jid)
   AND deleted_at IS NULL FOR UPDATE;
 SELECT * INTO j FROM lite_authorizations WHERE id=jid AND attempts=attempt AND status='checking'
   AND unit_id IS NULL FOR UPDATE;
 IF NOT FOUND THEN RETURN; END IF;
 IF a.id IS NULL OR EXISTS(SELECT FROM lite_upstream_deletions WHERE account_id=a.id) THEN
   UPDATE lite_authorizations SET status='skipped',reason='removed',lease_until=NULL,retry_at=NULL,updated_at=now() WHERE id=jid;
   RETURN;
 END IF;
 IF a.status<>'error' OR a.error_message NOT LIKE 'HTTP 401%' OR
    encode(sha256(convert_to(coalesce(a.credentials->>'access_token',''),'UTF8')),'hex')<>expected THEN
   UPDATE lite_authorizations SET status='verify',reason='changed',phase='',lease_until=NULL,retry_at=NULL,updated_at=now() WHERE id=jid;
   RETURN;
 END IF;
 material:=EXISTS(SELECT FROM lite_stock s JOIN lite_delivery_items d ON d.unit_id=s.id
   WHERE s.account_id=a.id AND s.product='account' AND s.state='used' AND s.void_at IS NULL
     AND nullif(d.sealed,'') IS NOT NULL) OR EXISTS(SELECT FROM lite_account_login_materials WHERE account_id=a.id);
 UPDATE lite_authorizations SET status=CASE WHEN material THEN 'login' ELSE 'waiting' END,
   reason=CASE WHEN material THEN '' ELSE 'login_credentials_missing' END,
   phase=CASE WHEN material THEN 'login_queued' ELSE 'login_failed' END,
   lease_until=NULL,retry_at=NULL,retry_count=0,updated_at=now() WHERE id=jid;
END;
$$;
