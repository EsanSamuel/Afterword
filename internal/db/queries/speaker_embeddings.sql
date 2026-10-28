-- db/queries/speaker_embeddings.sql

-- name: CreateSpeakerProfile :one
INSERT INTO
    speaker_profiles (
        organization_id,
        display_name,
        identity_status
    )
VALUES
    ($1, $2, 'unconfirmed')
RETURNING
    *;


-- name: GetSpeakerProfile :one
SELECT
    *
FROM
    speaker_profiles
WHERE
    id = $1
    AND organization_id = $2
LIMIT
    1;


-- name: ListSpeakerProfilesByOrganization :many
SELECT
    *
FROM
    speaker_profiles
WHERE
    organization_id = $1
ORDER BY
    created_at DESC;


-- name: UpdateSpeakerProfileName :one
UPDATE speaker_profiles
SET
    display_name = COALESCE($3, display_name),
    updated_at = NOW()
WHERE
    id = $1
    AND organization_id = $2
RETURNING
    *;


-- name: ConfirmSpeakerProfile :one
UPDATE speaker_profiles
SET
    identity_status = 'confirmed',
    updated_at = NOW()
WHERE
    id = $1
    AND organization_id = $2
RETURNING
    *;


-- name: InsertSpeakerEmbedding :one
INSERT INTO
    speaker_embeddings (
        organization_id,
        speaker_profile_id,
        meeting_id,
        model_name,
        model_version,
        dimensions,
        embedding,
        audio_duration_seconds
    )
VALUES
    ($1, $2, $3, $4, $5, 192, $6::vector(192), $7)
RETURNING
    id,
    organization_id,
    speaker_profile_id,
    meeting_id,
    model_name,
    model_version,
    dimensions,
    embedding::text AS embedding,
    audio_duration_seconds,
    created_at;


-- name: GetSpeakerEmbedding :one
SELECT
    id,
    organization_id,
    speaker_profile_id,
    meeting_id,
    model_name,
    model_version,
    dimensions,
    embedding::text AS embedding,
    audio_duration_seconds,
    created_at
FROM
    speaker_embeddings
WHERE
    id = $1
    AND organization_id = $2
LIMIT
    1;


-- name: ListSpeakerEmbeddingsByProfile :many
SELECT
    id,
    organization_id,
    speaker_profile_id,
    meeting_id,
    model_name,
    model_version,
    dimensions,
    embedding::text AS embedding,
    audio_duration_seconds,
    created_at
FROM
    speaker_embeddings
WHERE
    speaker_profile_id = $1
    AND organization_id = $2
ORDER BY
    created_at DESC;


-- name: FindClosestSpeakerEmbeddings :many
SELECT
    id AS embedding_id,
    speaker_profile_id,
    model_name,
    model_version,
    embedding <=> $1::vector(192) AS cosine_distance
FROM
    speaker_embeddings
WHERE
    organization_id = $2
    AND model_name = $3
ORDER BY
    embedding <=> $1::vector(192)
LIMIT
    $4;


-- name: DeleteSpeakerEmbedding :execrows
DELETE FROM
    speaker_embeddings
WHERE
    id = $1
    AND organization_id = $2;


-- name: DeleteSpeakerProfile :execrows
DELETE FROM
    speaker_profiles
WHERE
    id = $1
    AND organization_id = $2;


-- name: UpsertMeetingSpeaker :one
INSERT INTO
    meeting_speakers (
        meeting_id,
        organization_id,
        diarization_label,
        speaker_profile_id,
        match_status
    )
VALUES
    ($1, $2, $3, $4, $5)
ON CONFLICT (meeting_id, diarization_label)
DO UPDATE SET
    speaker_profile_id = EXCLUDED.speaker_profile_id,
    match_status = EXCLUDED.match_status
RETURNING
    *;


-- name: GetMeetingSpeaker :one
SELECT
    *
FROM
    meeting_speakers
WHERE
    meeting_id = $1
    AND diarization_label = $2
LIMIT
    1;


-- name: ListMeetingSpeakers :many
SELECT
    *
FROM
    meeting_speakers
WHERE
    meeting_id = $1
    AND organization_id = $2
ORDER BY
    created_at ASC;


-- name: ConfirmMeetingSpeaker :one
UPDATE meeting_speakers
SET
    match_status = 'confirmed'
WHERE
    id = $1
    AND organization_id = $2
    AND speaker_profile_id IS NOT NULL
RETURNING
    *;
