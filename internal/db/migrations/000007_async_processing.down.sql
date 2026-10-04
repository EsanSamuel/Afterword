-- 000007_async_processing.down.sql
DROP INDEX IF EXISTS idx_meetings_processing_status;

ALTER TABLE meetings
    DROP COLUMN IF EXISTS processing_status,
    DROP COLUMN IF EXISTS processing_progress,
    DROP COLUMN IF EXISTS current_step,
    DROP COLUMN IF EXISTS error_message;
