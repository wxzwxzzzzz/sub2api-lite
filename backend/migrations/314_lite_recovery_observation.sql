-- A successful recheck may re-enable a degraded account. Prefer a stable
-- alternative for expensive handoffs until the next independent healthy
-- check, or until the short observation period expires. Never change a pause.
CREATE FUNCTION lite_track_recovery() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.platform <> 'openai' THEN RETURN NEW; END IF;
    IF OLD.credentials->>'chatgpt_account_id' IS DISTINCT FROM NEW.credentials->>'chatgpt_account_id' THEN
        NEW.extra := NEW.extra - 'lite_recovered_at';
    ELSIF NOT OLD.schedulable AND OLD.disable_reason = 'degraded' AND NEW.schedulable THEN
        NEW.extra := COALESCE(NEW.extra, '{}'::jsonb) ||
            jsonb_build_object('lite_recovered_at', clock_timestamp());
    ELSIF NEW.extra ? 'lite_recovered_at' AND NEW.audio_check IS DISTINCT FROM OLD.audio_check
        AND NEW.audio_check->>'verdict' = 'healthy'
        AND lite_observed_time(NEW.audio_check->>'checked_at') >
            lite_observed_time(NEW.extra->>'lite_recovered_at') THEN
        NEW.extra := NEW.extra - 'lite_recovered_at';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER lite_track_recovery BEFORE UPDATE OF schedulable, audio_check, credentials
ON accounts FOR EACH ROW EXECUTE FUNCTION lite_track_recovery();
