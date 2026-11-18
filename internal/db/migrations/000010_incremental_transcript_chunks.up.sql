-- 000010_incremental_transcript_chunks.up.sql
ALTER TABLE transcript_segments
    ADD COLUMN chunk_index INTEGER NOT NULL DEFAULT -1,
    ADD COLUMN chunk_segment_index INTEGER NOT NULL DEFAULT -1;

CREATE UNIQUE INDEX idx_transcript_segments_chunk_position
    ON transcript_segments (meeting_id, chunk_index, chunk_segment_index)
    WHERE chunk_index >= 0 AND chunk_segment_index >= 0;
