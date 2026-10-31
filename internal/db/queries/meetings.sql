-- db/queries/meetings.sql
-- name: CreateMeeting :one
INSERT INTO
    meetings (
        id,
        title,
        organization_id,
        started_at,
        ended_at,
        duration_seconds,
        audio_path,
        video_path
    )
VALUES
    ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING
    *;

-- name: GetMeeting :one
SELECT
    *
FROM
    meetings
WHERE
    id = $1
LIMIT
    1;

-- name: ListMeetings :many
SELECT
    *
FROM
    meetings
WHERE
    organization_id = $1
ORDER BY
    created_at DESC;

-- name: ListMeetingsWithDecisionsAndActionItems :many
SELECT
    *
FROM
    meetings
    JOIN meeting_decisions ON meetings.id = meeting_decisions.meeting_id
    JOIN meeting_action_items ON meetings.id = meeting_action_items.meeting_id
ORDER BY
    meetings.created_at DESC;

-- name: UpdateMeeting :one
UPDATE meetings
SET
    title = $2,
    started_at = $3,
    ended_at = $4,
    duration_seconds = $5,
    audio_path = $6,
    video_path = $7,
    updated_at = NOW()
WHERE
    id = $1
RETURNING
    *;

-- name: UpdateMeetingSummary :one
UPDATE meetings
SET
    summary = $2
WHERE
    id = $1
RETURNING
    *;

-- name: DeleteMeeting :exec
DELETE FROM meetings
WHERE
    id = $1;

-- name: CreateMeetingDecision :one
INSERT INTO
    meeting_decisions (meeting_id, decision, timestamp_seconds)
VALUES
    ($1, $2, $3)
RETURNING
    *;

-- name: GetMeetingDecision :one
SELECT
    *
FROM
    meeting_decisions
WHERE
    id = $1
LIMIT
    1;

-- name: ListMeetingDecisions :many
SELECT
    *
FROM
    meeting_decisions
WHERE
    meeting_id = $1
ORDER BY
    timestamp_seconds ASC;

-- name: DeleteMeetingDecision :exec
DELETE FROM meeting_decisions
WHERE
    id = $1;

-- name: DeleteMeetingDecisions :exec
DELETE FROM meeting_decisions
WHERE
    meeting_id = $1;

-- name: CreateMeetingActionItem :one
INSERT INTO
    meeting_action_items (meeting_id, task, assignee, timestamp_seconds)
VALUES
    ($1, $2, $3, $4)
RETURNING
    *;

-- name: GetMeetingActionItem :one
SELECT
    *
FROM
    meeting_action_items
WHERE
    id = $1
LIMIT
    1;

-- name: ListMeetingActionItems :many
SELECT
    *
FROM
    meeting_action_items
WHERE
    meeting_id = $1
ORDER BY
    timestamp_seconds ASC;

-- name: ListIncompleteActionItems :many
SELECT
    *
FROM
    meeting_action_items
WHERE
    meeting_id = $1
    AND completed = FALSE
ORDER BY
    timestamp_seconds ASC;

-- name: UpdateMeetingActionItem :one
UPDATE meeting_action_items
SET
    task = $2,
    assignee = $3,
    timestamp_seconds = $4,
    completed = $5
WHERE
    id = $1
RETURNING
    *;

-- name: MarkActionItemCompleted :one
UPDATE meeting_action_items
SET
    completed = TRUE
WHERE
    id = $1
RETURNING
    *;

-- name: MarkActionItemIncomplete :one
UPDATE meeting_action_items
SET
    completed = FALSE
WHERE
    id = $1
RETURNING
    *;

-- name: DeleteMeetingActionItem :exec
DELETE FROM meeting_action_items
WHERE
    id = $1;

-- name: DeleteMeetingActionItems :exec
DELETE FROM meeting_action_items
WHERE
    meeting_id = $1;

-- name: CreateMeetingWithStatus :one
INSERT INTO
    meetings (
        id,
        title,
        organization_id,
        started_at,
        ended_at,
        duration_seconds,
        audio_path,
        video_path,
        processing_status,
        processing_progress,
        current_step,
        error_message
    )
VALUES
    ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING
    *;

-- name: UpdateMeetingProcessingStatus :one
UPDATE meetings
SET
    processing_status = $2,
    processing_progress = $3,
    current_step = $4,
    error_message = $5,
    updated_at = NOW()
WHERE
    id = $1
RETURNING
    *;

-- name: GetMeetingProcessingStatus :one
SELECT
    id,
    title,
    processing_status,
    processing_progress,
    current_step,
    error_message,
    updated_at
FROM
    meetings
WHERE
    id = $1
LIMIT
    1;

-- name: CreateMeetingParticipant :one
INSERT INTO
    meeting_participants (meeting_id, name, email, role, joined_at, left_at)
VALUES
    ($1, $2, $3, $4, $5, $6)
RETURNING
    *;

-- name: GetMeetingParticipant :one
SELECT
    *
FROM
    meeting_participants
WHERE
    id = $1
LIMIT
    1;

-- name: ListMeetingParticipants :many
SELECT
    *
FROM
    meeting_participants
WHERE
    meeting_id = $1
ORDER BY
    joined_at ASC, name ASC;

-- name: DeleteMeetingParticipant :exec
DELETE FROM meeting_participants
WHERE
    id = $1;

-- name: DeleteMeetingParticipants :exec
DELETE FROM meeting_participants
WHERE
    meeting_id = $1;