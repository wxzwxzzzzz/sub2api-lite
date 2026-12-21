-- Existing workspaces have at most one live proxy. Keep its ID and endpoint.
ALTER TABLE proxies ADD COLUMN lite_global boolean NOT NULL DEFAULT false,
                    ADD COLUMN lite_revision bigint NOT NULL DEFAULT 1;
UPDATE proxies SET lite_global = true WHERE deleted_at IS NULL;
DROP INDEX IF EXISTS lite_one_proxy;
CREATE UNIQUE INDEX lite_one_global_proxy ON proxies ((1)) WHERE lite_global AND deleted_at IS NULL;
CREATE UNIQUE INDEX lite_proxy_node_name ON proxies (lower(name)) WHERE NOT lite_global AND deleted_at IS NULL;

-- The choice survives a change of global proxy. proxy_id is the resolved FK used by
-- all existing readers. extra is only a read projection for existing account DTOs.
ALTER TABLE accounts ADD COLUMN lite_proxy_choice bigint NOT NULL DEFAULT 0 CHECK (lite_proxy_choice >= -1);
DROP TRIGGER IF EXISTS lite_account_proxy ON accounts;
CREATE OR REPLACE FUNCTION lite_assign_proxy() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    chosen bigint;
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.lite_proxy_choice := coalesce(NEW.proxy_id, 0);
        IF NEW.parent_account_id IS NOT NULL THEN
            SELECT lite_proxy_choice INTO STRICT NEW.lite_proxy_choice FROM accounts
              WHERE id = NEW.parent_account_id AND deleted_at IS NULL FOR SHARE;
        END IF;
    END IF;
    IF TG_OP = 'INSERT' OR NEW.lite_proxy_choice IS DISTINCT FROM OLD.lite_proxy_choice
       OR NEW.proxy_id IS DISTINCT FROM OLD.proxy_id OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at THEN
        IF NEW.lite_proxy_choice = 0 THEN
            SELECT id INTO chosen FROM proxies WHERE lite_global AND status='active' AND deleted_at IS NULL;
        ELSIF NEW.lite_proxy_choice > 0 THEN
            SELECT id INTO chosen FROM proxies WHERE id=NEW.lite_proxy_choice AND NOT lite_global
              AND deleted_at IS NULL AND status='active' AND (expires_at IS NULL OR expires_at > now()) FOR SHARE;
            IF chosen IS NULL THEN
                RAISE EXCEPTION 'Lite proxy unavailable' USING ERRCODE='23514', CONSTRAINT='lite_account_proxy_available';
            END IF;
        END IF;
        NEW.proxy_id := chosen;
    END IF;
    IF NEW.lite_proxy_choice = 0 THEN
        NEW.extra := NEW.extra - 'lite_proxy_choice';
    ELSE
        NEW.extra := jsonb_set(coalesce(NEW.extra,'{}'::jsonb),'{lite_proxy_choice}',to_jsonb(NEW.lite_proxy_choice));
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER lite_account_proxy BEFORE INSERT OR UPDATE OF proxy_id, lite_proxy_choice, extra, deleted_at ON accounts
FOR EACH ROW EXECUTE FUNCTION lite_assign_proxy();

-- Updating a parent and its shadows is a single transaction. A shadow created
-- in parallel locks the parent in lite_assign_proxy and reads its current choice.
CREATE FUNCTION lite_sync_shadow_proxy() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE accounts SET lite_proxy_choice=NEW.lite_proxy_choice,updated_at=now()
     WHERE parent_account_id=NEW.id AND deleted_at IS NULL AND lite_proxy_choice<>NEW.lite_proxy_choice;
    RETURN NEW;
END;
$$;
CREATE TRIGGER lite_shadow_proxy AFTER UPDATE OF lite_proxy_choice ON accounts
FOR EACH ROW WHEN (OLD.lite_proxy_choice IS DISTINCT FROM NEW.lite_proxy_choice)
EXECUTE FUNCTION lite_sync_shadow_proxy();
