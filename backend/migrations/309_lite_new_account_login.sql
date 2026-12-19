-- 首次登录没有采购来源，资料随任务保存，登录成功后才创建账号。
CREATE TABLE lite_new_account_logins (
 job_id bigint PRIMARY KEY REFERENCES lite_authorizations(id) ON DELETE CASCADE,
 email text NOT NULL UNIQUE, fingerprint text NOT NULL, sealed text NOT NULL
);

CREATE FUNCTION lite_queue_new_account_login(request uuid,p jsonb) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE j lite_authorizations; item jsonb:=p->'items'->0; mail text; old lite_operations;
 fp bytea:=sha256(convert_to(jsonb_build_object('name',p->>'name','fingerprint',item->>'fingerprint')::text,'UTF8'));
BEGIN
 PERFORM set_config('lite.trace_id',request::text,true);
 IF jsonb_array_length(p->'items') IS DISTINCT FROM 1 OR coalesce(item->>'sealed','')=''
    OR coalesce(item->>'email','')='' OR coalesce(item->>'fingerprint','')='' THEN
   RAISE EXCEPTION '请填写当前账号的登录资料';
 END IF;
 mail:=lower(btrim(item->>'email'));
 INSERT INTO lite_operations(request_id,action,fingerprint) VALUES(request,'add_login',fp) ON CONFLICT DO NOTHING;
 IF NOT FOUND THEN
   SELECT * INTO STRICT old FROM lite_operations WHERE request_id=request;
   IF old.action<>'add_login' OR old.fingerprint<>fp THEN RAISE EXCEPTION '请求编号已被其他操作使用'; END IF;
   RETURN old.result;
 END IF;
 -- 同一邮箱只启动一个首次登录任务，重复提交可继续查看原任务。
 PERFORM pg_advisory_xact_lock(hashtextextended('lite_new_login:'||mail,0));
 SELECT a.* INTO j FROM lite_authorizations a JOIN lite_new_account_logins m ON m.job_id=a.id
   WHERE m.email=mail FOR UPDATE OF a;
 IF j.id IS NOT NULL AND j.status IN ('login','checking') THEN
   UPDATE lite_operations SET result=j.id WHERE request_id=request;
   INSERT INTO lite_activity(scope,step,outcome,job_id) VALUES('authorization','add_login','ok',j.id);
   RETURN j.id;
 END IF;
 IF j.id IS NULL THEN
   INSERT INTO lite_authorizations(proposed_name,status,phase,automatic,batch_id)
     VALUES(coalesce(nullif(btrim(p->>'name'),''),item->>'email'),'login','login_queued',false,request)
     RETURNING * INTO j;
 ELSE
   PERFORM set_config('lite.explicit_login',j.id::text,true);
   UPDATE lite_authorizations SET proposed_name=coalesce(nullif(btrim(p->>'name'),''),item->>'email'),
     status='login',reason='',phase='login_queued',automatic=false,retry_at=NULL,retry_count=0,
     lease_until=NULL,updated_at=now() WHERE id=j.id;
 END IF;
 INSERT INTO lite_new_account_logins(job_id,email,fingerprint,sealed)
   VALUES(j.id,mail,item->>'fingerprint',item->>'sealed') ON CONFLICT(job_id)
   DO UPDATE SET email=excluded.email,fingerprint=excluded.fingerprint,sealed=excluded.sealed;
 UPDATE lite_operations SET result=j.id WHERE request_id=request;
 INSERT INTO lite_activity(scope,step,outcome,job_id) VALUES('authorization','add_login','ok',j.id);
 RETURN j.id;
END;
$$;

-- 库存首登、已有账号补登和直接添加账号共用领取、重试与人工接力流程。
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
      WHERE j.unit_id IS NULL AND j.account_id=m.account_id AND a.deleted_at IS NULL)
   AND NOT EXISTS(SELECT FROM lite_new_account_logins m
      WHERE m.job_id=j.id AND j.account_id IS NULL AND j.unit_id IS NULL AND nullif(m.sealed,'') IS NOT NULL);
 RETURN QUERY
 WITH next AS (
   SELECT j.id,coalesce(s.id,0) AS uid,coalesce(s.order_id,0) AS oid,
     CASE WHEN j.account_id IS NULL THEN coalesce(s.label,f.email) ELSE coalesce(nullif(a.credentials->>'email',''),
       nullif(a.extra->>'email_address',''),nullif(a.extra->>'email',''),m.email,
       CASE WHEN position('@' IN s.label)>0 THEN s.label ELSE '' END) END AS mail,
     coalesce(nullif(d.sealed,''),m.sealed,f.sealed) AS material,gen_random_uuid()::text AS trace,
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
   LEFT JOIN lite_new_account_logins f ON f.job_id=j.id AND j.account_id IS NULL AND j.unit_id IS NULL
   WHERE coalesce(nullif(d.sealed,''),m.sealed,f.sealed) IS NOT NULL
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

CREATE FUNCTION lite_complete_new_account_login(jid bigint,attempt integer,trace text,creds jsonb)
 RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE j lite_authorizations; m lite_new_account_logins; aid bigint; uid bigint;
 mail text:=btrim(creds->>'email'); upstream text:=creds->>'chatgpt_account_id';
BEGIN
 PERFORM set_config('lite.trace_id',trace,true);
 SELECT * INTO j FROM lite_authorizations WHERE id=jid AND attempts=attempt AND status='checking'
   AND account_id IS NULL AND unit_id IS NULL FOR UPDATE;
 IF NOT FOUND THEN RETURN 0; END IF;
 SELECT * INTO STRICT m FROM lite_new_account_logins WHERE job_id=j.id;
 IF coalesce(mail,'')='' OR lower(mail)<>m.email OR coalesce(upstream,'')=''
    OR coalesce(creds->>'access_token','')='' OR coalesce(creds->>'refresh_token','')='' THEN
   RAISE EXCEPTION '登录身份与填写资料不一致';
 END IF;
 -- 同一上游身份复用原账号，保留原名称、暂停选择和采购来源。
 PERFORM pg_advisory_xact_lock(hashtextextended('lite_new_identity:'||upstream,0));
 SELECT id INTO aid FROM accounts WHERE deleted_at IS NULL AND platform='openai' AND type='oauth'
   AND parent_account_id IS NULL AND credentials->>'chatgpt_account_id'=upstream ORDER BY id LIMIT 1 FOR UPDATE;
 IF aid IS NULL THEN
   INSERT INTO accounts(name,platform,type,credentials,status,extra)
     VALUES(coalesce(nullif(j.proposed_name,''),mail),'openai','oauth',creds,'active',
       '{"concurrency_mode":"auto"}'::jsonb) RETURNING id INTO aid;
 END IF;
 UPDATE lite_authorizations SET account_id=aid,status='done',reason='verified',phase='login_complete',
   lease_until=NULL,retry_at=NULL,retry_count=0,updated_at=now() WHERE id=j.id;
 UPDATE lite_authorizations SET status='done',reason='verified',phase='login_complete',
   lease_until=NULL,retry_at=NULL,retry_count=0,updated_at=now()
   WHERE account_id=aid AND unit_id IS NULL AND status NOT IN ('done','skipped');
 UPDATE accounts SET credentials=credentials||creds,status='active',error_message='',updated_at=now() WHERE id=aid;
 INSERT INTO account_groups(account_id,group_id)
   SELECT aid,id FROM groups WHERE platform='openai' AND deleted_at IS NULL ORDER BY id LIMIT 1
   ON CONFLICT DO NOTHING;
 SELECT s.id INTO uid FROM lite_stock s WHERE s.account_id=aid AND s.product='account'
   AND s.state='used' AND s.void_at IS NULL ORDER BY s.id LIMIT 1;
 IF uid IS NULL THEN
   INSERT INTO lite_account_login_materials(account_id,email,fingerprint,sealed)
     VALUES(aid,m.email,m.fingerprint,m.sealed) ON CONFLICT(account_id)
     DO UPDATE SET email=excluded.email,fingerprint=excluded.fingerprint,sealed=excluded.sealed;
 ELSE
   INSERT INTO lite_delivery_items(unit_id,fingerprint,sealed) VALUES(uid,m.fingerprint,m.sealed)
     ON CONFLICT(unit_id) DO UPDATE SET fingerprint=excluded.fingerprint,sealed=excluded.sealed;
   DELETE FROM lite_account_login_materials WHERE account_id=aid;
 END IF;
 DELETE FROM lite_new_account_logins WHERE job_id=j.id;
 INSERT INTO scheduler_outbox(event_type,account_id) VALUES('account_changed',aid);
 RETURN aid;
END;
$$;
