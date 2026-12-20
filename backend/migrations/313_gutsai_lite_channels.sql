-- One channel is an OpenAI scheduling group with one gateway key. Keep the
-- existing group, key, usage IDs and account links when upgrading a workspace.
DROP INDEX IF EXISTS lite_one_group;
DROP INDEX IF EXISTS lite_one_key;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS lite_all_accounts boolean NOT NULL DEFAULT false;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS lite_channel_revision bigint NOT NULL DEFAULT 1;

UPDATE api_keys SET group_id = g.id FROM groups g
WHERE api_keys.deleted_at IS NULL AND api_keys.group_id IS NULL
  AND g.deleted_at IS NULL AND g.name = 'OpenAI' AND g.platform = 'openai';
CREATE UNIQUE INDEX IF NOT EXISTS lite_one_key_per_group ON api_keys(group_id) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS lite_channel_name ON groups(lower(name)) WHERE deleted_at IS NULL;

-- The previous scheduler saw every live OpenAI account, including imports
-- missing a membership. Preserve that scope before enabling group isolation.
INSERT INTO account_groups (account_id, group_id)
SELECT a.id, g.id FROM accounts a CROSS JOIN groups g
WHERE a.platform = 'openai' AND a.deleted_at IS NULL
  AND g.name = 'OpenAI' AND g.platform = 'openai' AND g.deleted_at IS NULL
ON CONFLICT DO NOTHING;

-- Manual imports, OAuth and inventory jobs all bind to the default group.
-- Propagate new members only to channels explicitly following the full pool.
CREATE OR REPLACE FUNCTION lite_follow_openai_pool() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM groups WHERE id = NEW.group_id AND name = 'OpenAI' AND deleted_at IS NULL) THEN
        INSERT INTO account_groups (account_id, group_id)
        SELECT NEW.account_id, g.id FROM groups g
        WHERE g.lite_all_accounts AND g.platform = 'openai' AND g.deleted_at IS NULL AND g.id <> NEW.group_id
        ON CONFLICT DO NOTHING;
    END IF;
    RETURN NEW;
END
$$;
DROP TRIGGER IF EXISTS lite_follow_openai_pool ON account_groups;
CREATE TRIGGER lite_follow_openai_pool AFTER INSERT ON account_groups
FOR EACH ROW EXECUTE FUNCTION lite_follow_openai_pool();
