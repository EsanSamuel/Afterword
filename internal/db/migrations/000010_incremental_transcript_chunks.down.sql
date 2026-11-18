-- 000010_incremental_transcript_chunks.down.sql
DROP INDEX IF EXISTS idx_transcript_segments_chunk_position;
ALTER TABLE transcript_segments
    DROP COLUMN IF EXISTS chunk_segment_index,
    DROP COLUMN IF EXISTS chunk_index;
