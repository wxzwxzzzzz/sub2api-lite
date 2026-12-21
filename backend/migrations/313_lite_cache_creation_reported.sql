-- NULL preserves pre-upgrade rows where a zero could also mean no report.
ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS cache_creation_reported BOOLEAN;
