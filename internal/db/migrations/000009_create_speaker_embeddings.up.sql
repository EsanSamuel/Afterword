-- 000009_create_speaker_embeddings.up.sql

-- Requires pgvector to be installed in the database.
CREATE EXTENSION IF NOT EXISTS vector;

-- Persistent speaker identity within an organization.
CREATE TABLE speaker_profiles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    organization_id UUID NOT NULL
        REFERENCES organizations(id) ON DELETE CASCADE,

    display_name TEXT,

    -- Indicates how this identity was established.
    identity_status TEXT NOT NULL DEFAULT 'unconfirmed'
        CHECK (
            identity_status IN (
                'unconfirmed',
                'confirmed'
            )
        ),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (id, organization_id)
);

CREATE INDEX idx_speaker_profiles_org
    ON speaker_profiles (organization_id);


-- One row per voice sample / embedding.
CREATE TABLE speaker_embeddings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    organization_id UUID NOT NULL,
    speaker_profile_id UUID NOT NULL,

    -- Optional link to the meeting that produced this sample.
    meeting_id UUID REFERENCES meetings(id) ON DELETE SET NULL,

    model_name TEXT NOT NULL,
    model_version TEXT NOT NULL DEFAULT '1',

    dimensions INTEGER NOT NULL DEFAULT 192
        CHECK (dimensions = 192),

    embedding VECTOR(192) NOT NULL,

    audio_duration_seconds REAL
        CHECK (
            audio_duration_seconds IS NULL
            OR audio_duration_seconds >= 0
        ),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    FOREIGN KEY (speaker_profile_id, organization_id)
        REFERENCES speaker_profiles(id, organization_id)
        ON DELETE CASCADE,

    CHECK (vector_dims(embedding) = dimensions)
);

CREATE INDEX idx_speaker_embeddings_profile
    ON speaker_embeddings (speaker_profile_id);

CREATE INDEX idx_speaker_embeddings_org
    ON speaker_embeddings (organization_id);


-- Connect a meeting-local diarization label to a profile.
CREATE TABLE meeting_speakers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    meeting_id UUID NOT NULL
        REFERENCES meetings(id) ON DELETE CASCADE,

    organization_id UUID NOT NULL
        REFERENCES organizations(id) ON DELETE CASCADE,

    speaker_profile_id UUID,

    diarization_label TEXT NOT NULL,

    match_status TEXT NOT NULL DEFAULT 'unmatched'
        CHECK (
            match_status IN (
                'unmatched',
                'suggested',
                'confirmed'
            )
        ),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (meeting_id, diarization_label),

    FOREIGN KEY (speaker_profile_id, organization_id)
        REFERENCES speaker_profiles(id, organization_id)
        ON DELETE SET NULL
);
