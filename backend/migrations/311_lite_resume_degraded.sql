-- Opt in separately from periodic checks and automatic pausing.
ALTER TABLE account_automation_config
    ADD COLUMN resume_on_recovery boolean NOT NULL DEFAULT false;
