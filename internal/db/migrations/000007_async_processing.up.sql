-- 000007_async_processing.up.sql
ALTER TABLE meetings
    ADD COLUMN IF NOT EXISTS processing_status VARCHAR(50) NOT NULL DEFAULT 'COMPLETED',
    ADD COLUMN IF NOT EXISTS processing_progress INT NOT NULL DEFAULT 100,
    ADD COLUMN IF NOT EXISTS current_step VARCHAR(100) DEFAULT 'Finished',
    ADD COLUMN IF NOT EXISTS error_message TEXT DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_meetings_processing_status ON meetings (processing_status);
