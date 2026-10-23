-- 000008_meeting_participants.up.sql
CREATE TABLE
    meeting_participants (
        id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
        meeting_id UUID NOT NULL REFERENCES meetings (id) ON DELETE CASCADE,
        name TEXT NOT NULL,
        email TEXT,
        role TEXT NOT NULL DEFAULT 'participant',
        joined_at TIMESTAMPTZ,
        left_at TIMESTAMPTZ,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE INDEX idx_participants_meeting ON meeting_participants (meeting_id);
