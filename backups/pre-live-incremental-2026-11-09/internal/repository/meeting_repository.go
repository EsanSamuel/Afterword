package repository

import (
	"context"
	"time"

	"example.com/internal/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Meeting struct {
	ID                 uuid.UUID `json:"id"`
	Title              string    `json:"title"`
	Summary            string    `json:"summary"`
	OrganizationId     uuid.UUID `json:"organization_id"`
	StartedAt          time.Time `json:"started_at"`
	EndedAt            time.Time `json:"ended_at"`
	DurationSeconds    float64   `json:"duration_seconds"`
	AudioPath          string    `json:"audio_path"`
	VideoPath          string    `json:"video_path"`
	ProcessingStatus   string    `json:"processing_status"`
	ProcessingProgress int       `json:"processing_progress"`
	CurrentStep        string    `json:"current_step"`
	ErrorMessage       string    `json:"error_message"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type MeetingDecision struct {
	ID               uuid.UUID `json:"id"`
	MeetingID        uuid.UUID `json:"meeting_id"`
	Decision         string    `json:"decision"`
	TimestampSeconds float64   `json:"timestamp_seconds"`
	CreatedAt        time.Time `json:"created_at"`
}

type MeetingActionItem struct {
	ID               uuid.UUID `json:"id"`
	MeetingID        uuid.UUID `json:"meeting_id"`
	Task             string    `json:"task"`
	Assignee         string    `json:"assignee"`
	TimestampSeconds float64   `json:"timestamp_seconds"`
	Completed        bool      `json:"completed"`
	CreatedAt        time.Time `json:"created_at"`
}

type MeetingParticipant struct {
	ID        uuid.UUID `json:"id"`
	MeetingID uuid.UUID `json:"meeting_id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	JoinedAt  time.Time `json:"joined_at"`
	LeftAt    time.Time `json:"left_at,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type MeetingRepository interface {
	// Meetings
	CreateMeeting(ctx context.Context, m Meeting) (Meeting, error)
	CreateMeetingWithStatus(ctx context.Context, m Meeting) (Meeting, error)
	GetMeeting(ctx context.Context, id uuid.UUID) (Meeting, error)
	ListMeetings(ctx context.Context, OrganizationID uuid.UUID) ([]Meeting, error)
	UpdateMeeting(ctx context.Context, m Meeting) (Meeting, error)
	UpdateMeetingProcessingStatus(ctx context.Context, id uuid.UUID, status string, progress int, currentStep string, errorMessage string) (Meeting, error)
	GetMeetingProcessingStatus(ctx context.Context, id uuid.UUID) (Meeting, error)
	DeleteMeeting(ctx context.Context, id uuid.UUID) error
	AddSummary(ctx context.Context, id uuid.UUID, summary string) error

	// Decisions
	CreateMeetingDecision(ctx context.Context, d MeetingDecision) (MeetingDecision, error)
	GetMeetingDecision(ctx context.Context, id uuid.UUID) (MeetingDecision, error)
	ListMeetingDecisions(ctx context.Context, meetingID uuid.UUID) ([]MeetingDecision, error)
	DeleteMeetingDecision(ctx context.Context, id uuid.UUID) error
	DeleteMeetingDecisions(ctx context.Context, meetingID uuid.UUID) error

	// Action items
	CreateMeetingActionItem(ctx context.Context, a MeetingActionItem) (MeetingActionItem, error)
	GetMeetingActionItem(ctx context.Context, id uuid.UUID) (MeetingActionItem, error)
	ListMeetingActionItems(ctx context.Context, meetingID uuid.UUID) ([]MeetingActionItem, error)
	ListIncompleteActionItems(ctx context.Context, meetingID uuid.UUID) ([]MeetingActionItem, error)
	UpdateMeetingActionItem(ctx context.Context, a MeetingActionItem) (MeetingActionItem, error)
	MarkActionItemCompleted(ctx context.Context, id uuid.UUID) (MeetingActionItem, error)
	MarkActionItemIncomplete(ctx context.Context, id uuid.UUID) (MeetingActionItem, error)
	DeleteMeetingActionItem(ctx context.Context, id uuid.UUID) error
	DeleteMeetingActionItems(ctx context.Context, meetingID uuid.UUID) error

	// Participants
	CreateMeetingParticipant(ctx context.Context, p MeetingParticipant) (MeetingParticipant, error)
	GetMeetingParticipant(ctx context.Context, id uuid.UUID) (MeetingParticipant, error)
	ListMeetingParticipants(ctx context.Context, meetingID uuid.UUID) ([]MeetingParticipant, error)
	DeleteMeetingParticipant(ctx context.Context, id uuid.UUID) error
	DeleteMeetingParticipants(ctx context.Context, meetingID uuid.UUID) error
}

type meetingRepository struct {
	q *sqlc.Queries
}

func NewMeetingRepository(pool *pgxpool.Pool) MeetingRepository {
	return &meetingRepository{q: sqlc.New(pool)}
}

// ---- Meetings ----

func (r *meetingRepository) CreateMeeting(ctx context.Context, m Meeting) (Meeting, error) {
	if m.ID == uuid.Nil {
		m.ID = uuid.New()
	}
	row, err := r.q.CreateMeeting(ctx, sqlc.CreateMeetingParams{
		ID:              pgtype.UUID{Bytes: m.ID, Valid: true},
		Title:           m.Title,
		StartedAt:       pgtype.Timestamptz{Time: m.StartedAt, Valid: true},
		EndedAt:         pgtype.Timestamptz{Time: m.EndedAt, Valid: true},
		DurationSeconds: pgtype.Float8{Float64: m.DurationSeconds, Valid: true},
		AudioPath:       pgtype.Text{String: m.AudioPath, Valid: m.AudioPath != ""},
		VideoPath:       pgtype.Text{String: m.VideoPath, Valid: m.VideoPath != ""},
		OrganizationID:  pgtype.UUID{Bytes: m.OrganizationId, Valid: true},
	})
	if err != nil {
		return Meeting{}, err
	}
	return meetingFromRow(row), nil
}

func (r *meetingRepository) CreateMeetingWithStatus(ctx context.Context, m Meeting) (Meeting, error) {
	if m.ID == uuid.Nil {
		m.ID = uuid.New()
	}
	if m.ProcessingStatus == "" {
		m.ProcessingStatus = "QUEUED"
	}
	row, err := r.q.CreateMeetingWithStatus(ctx, sqlc.CreateMeetingWithStatusParams{
		ID:                 pgtype.UUID{Bytes: m.ID, Valid: true},
		Title:              m.Title,
		OrganizationID:     pgtype.UUID{Bytes: m.OrganizationId, Valid: true},
		StartedAt:          pgtype.Timestamptz{Time: m.StartedAt, Valid: true},
		EndedAt:            pgtype.Timestamptz{Time: m.EndedAt, Valid: true},
		DurationSeconds:    pgtype.Float8{Float64: m.DurationSeconds, Valid: true},
		AudioPath:          pgtype.Text{String: m.AudioPath, Valid: m.AudioPath != ""},
		VideoPath:          pgtype.Text{String: m.VideoPath, Valid: m.VideoPath != ""},
		ProcessingStatus:   m.ProcessingStatus,
		ProcessingProgress: int32(m.ProcessingProgress),
		CurrentStep:        pgtype.Text{String: m.CurrentStep, Valid: m.CurrentStep != ""},
		ErrorMessage:       pgtype.Text{String: m.ErrorMessage, Valid: m.ErrorMessage != ""},
	})
	if err != nil {
		return Meeting{}, err
	}
	return meetingFromRow(row), nil
}

func (r *meetingRepository) UpdateMeetingProcessingStatus(ctx context.Context, id uuid.UUID, status string, progress int, currentStep string, errorMessage string) (Meeting, error) {
	row, err := r.q.UpdateMeetingProcessingStatus(ctx, sqlc.UpdateMeetingProcessingStatusParams{
		ID:                 pgtype.UUID{Bytes: id, Valid: true},
		ProcessingStatus:   status,
		ProcessingProgress: int32(progress),
		CurrentStep:        pgtype.Text{String: currentStep, Valid: currentStep != ""},
		ErrorMessage:       pgtype.Text{String: errorMessage, Valid: errorMessage != ""},
	})
	if err != nil {
		return Meeting{}, err
	}
	return meetingFromRow(row), nil
}

func (r *meetingRepository) GetMeetingProcessingStatus(ctx context.Context, id uuid.UUID) (Meeting, error) {
	row, err := r.q.GetMeetingProcessingStatus(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return Meeting{}, err
	}
	return Meeting{
		ID:                 uuid.UUID(row.ID.Bytes),
		Title:              row.Title,
		ProcessingStatus:   row.ProcessingStatus,
		ProcessingProgress: int(row.ProcessingProgress),
		CurrentStep:        row.CurrentStep.String,
		ErrorMessage:       row.ErrorMessage.String,
		UpdatedAt:          row.UpdatedAt.Time,
	}, nil
}

func (r *meetingRepository) GetMeeting(ctx context.Context, id uuid.UUID) (Meeting, error) {
	row, err := r.q.GetMeeting(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return Meeting{}, err
	}
	return meetingFromRow(row), nil
}

func (r *meetingRepository) ListMeetings(ctx context.Context, OrganizationID uuid.UUID) ([]Meeting, error) {
	rows, err := r.q.ListMeetings(ctx, pgtype.UUID{Bytes: OrganizationID, Valid: true})
	if err != nil {
		return nil, err
	}
	meetings := make([]Meeting, len(rows))
	for i, row := range rows {
		meetings[i] = meetingFromRow(row)
	}
	return meetings, nil
}

func (r *meetingRepository) UpdateMeeting(ctx context.Context, m Meeting) (Meeting, error) {
	row, err := r.q.UpdateMeeting(ctx, sqlc.UpdateMeetingParams{
		ID:              pgtype.UUID{Bytes: m.ID, Valid: true},
		Title:           m.Title,
		StartedAt:       pgtype.Timestamptz{Time: m.StartedAt, Valid: true},
		EndedAt:         pgtype.Timestamptz{Time: m.EndedAt, Valid: true},
		DurationSeconds: pgtype.Float8{Float64: m.DurationSeconds, Valid: true},
		AudioPath:       pgtype.Text{String: m.AudioPath, Valid: m.AudioPath != ""},
		VideoPath:       pgtype.Text{String: m.VideoPath, Valid: m.VideoPath != ""},
	})
	if err != nil {
		return Meeting{}, err
	}
	return meetingFromRow(row), nil
}

func (r *meetingRepository) DeleteMeeting(ctx context.Context, id uuid.UUID) error {
	return r.q.DeleteMeeting(ctx, pgtype.UUID{Bytes: id, Valid: true})
}

// ---- Decisions ----

func (r *meetingRepository) CreateMeetingDecision(ctx context.Context, d MeetingDecision) (MeetingDecision, error) {
	row, err := r.q.CreateMeetingDecision(ctx, sqlc.CreateMeetingDecisionParams{
		MeetingID:        pgtype.UUID{Bytes: d.MeetingID, Valid: true},
		Decision:         d.Decision,
		TimestampSeconds: d.TimestampSeconds,
	})
	if err != nil {
		return MeetingDecision{}, err
	}
	return decisionFromRow(row), nil
}

func (r *meetingRepository) AddSummary(ctx context.Context, id uuid.UUID, summary string) error {
	_, err := r.q.UpdateMeetingSummary(ctx, sqlc.UpdateMeetingSummaryParams{
		ID:      pgtype.UUID{Bytes: id, Valid: true},
		Summary: pgtype.Text{String: summary, Valid: summary != ""},
	})
	if err != nil {
		return err
	}
	return nil
}

func (r *meetingRepository) GetMeetingDecision(ctx context.Context, id uuid.UUID) (MeetingDecision, error) {
	row, err := r.q.GetMeetingDecision(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return MeetingDecision{}, err
	}
	return decisionFromRow(row), nil
}

func (r *meetingRepository) ListMeetingDecisions(ctx context.Context, meetingID uuid.UUID) ([]MeetingDecision, error) {
	rows, err := r.q.ListMeetingDecisions(ctx, pgtype.UUID{Bytes: meetingID, Valid: true})
	if err != nil {
		return nil, err
	}
	decisions := make([]MeetingDecision, len(rows))
	for i, row := range rows {
		decisions[i] = decisionFromRow(row)
	}
	return decisions, nil
}

func (r *meetingRepository) DeleteMeetingDecision(ctx context.Context, id uuid.UUID) error {
	return r.q.DeleteMeetingDecision(ctx, pgtype.UUID{Bytes: id, Valid: true})
}

func (r *meetingRepository) DeleteMeetingDecisions(ctx context.Context, meetingID uuid.UUID) error {
	return r.q.DeleteMeetingDecisions(ctx, pgtype.UUID{Bytes: meetingID, Valid: true})
}

// ---- Action items ----

func (r *meetingRepository) CreateMeetingActionItem(ctx context.Context, a MeetingActionItem) (MeetingActionItem, error) {
	row, err := r.q.CreateMeetingActionItem(ctx, sqlc.CreateMeetingActionItemParams{
		MeetingID:        pgtype.UUID{Bytes: a.MeetingID, Valid: true},
		Task:             a.Task,
		Assignee:         pgtype.Text{String: a.Assignee, Valid: a.Assignee != ""},
		TimestampSeconds: a.TimestampSeconds,
	})
	if err != nil {
		return MeetingActionItem{}, err
	}
	return actionItemFromRow(row), nil
}

func (r *meetingRepository) GetMeetingActionItem(ctx context.Context, id uuid.UUID) (MeetingActionItem, error) {
	row, err := r.q.GetMeetingActionItem(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return MeetingActionItem{}, err
	}
	return actionItemFromRow(row), nil
}

func (r *meetingRepository) ListMeetingActionItems(ctx context.Context, meetingID uuid.UUID) ([]MeetingActionItem, error) {
	rows, err := r.q.ListMeetingActionItems(ctx, pgtype.UUID{Bytes: meetingID, Valid: true})
	if err != nil {
		return nil, err
	}
	items := make([]MeetingActionItem, len(rows))
	for i, row := range rows {
		items[i] = actionItemFromRow(row)
	}
	return items, nil
}

func (r *meetingRepository) ListIncompleteActionItems(ctx context.Context, meetingID uuid.UUID) ([]MeetingActionItem, error) {
	rows, err := r.q.ListIncompleteActionItems(ctx, pgtype.UUID{Bytes: meetingID, Valid: true})
	if err != nil {
		return nil, err
	}
	items := make([]MeetingActionItem, len(rows))
	for i, row := range rows {
		items[i] = actionItemFromRow(row)
	}
	return items, nil
}

func (r *meetingRepository) UpdateMeetingActionItem(ctx context.Context, a MeetingActionItem) (MeetingActionItem, error) {
	row, err := r.q.UpdateMeetingActionItem(ctx, sqlc.UpdateMeetingActionItemParams{
		ID:               pgtype.UUID{Bytes: a.ID, Valid: true},
		Task:             a.Task,
		Assignee:         pgtype.Text{String: a.Assignee, Valid: a.Assignee != ""},
		TimestampSeconds: a.TimestampSeconds,
		Completed:        a.Completed,
	})
	if err != nil {
		return MeetingActionItem{}, err
	}
	return actionItemFromRow(row), nil
}

func (r *meetingRepository) MarkActionItemCompleted(ctx context.Context, id uuid.UUID) (MeetingActionItem, error) {
	row, err := r.q.MarkActionItemCompleted(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return MeetingActionItem{}, err
	}
	return actionItemFromRow(row), nil
}

func (r *meetingRepository) MarkActionItemIncomplete(ctx context.Context, id uuid.UUID) (MeetingActionItem, error) {
	row, err := r.q.MarkActionItemIncomplete(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return MeetingActionItem{}, err
	}
	return actionItemFromRow(row), nil
}

func (r *meetingRepository) DeleteMeetingActionItem(ctx context.Context, id uuid.UUID) error {
	return r.q.DeleteMeetingActionItem(ctx, pgtype.UUID{Bytes: id, Valid: true})
}

func (r *meetingRepository) DeleteMeetingActionItems(ctx context.Context, meetingID uuid.UUID) error {
	return r.q.DeleteMeetingActionItems(ctx, pgtype.UUID{Bytes: meetingID, Valid: true})
}

// ---- row -> domain mapping ----

func meetingFromRow(row sqlc.Meeting) Meeting {
	return Meeting{
		ID:                 uuid.UUID(row.ID.Bytes),
		Title:              row.Title,
		Summary:            row.Summary.String,
		OrganizationId:     uuid.UUID(row.OrganizationID.Bytes),
		StartedAt:          row.StartedAt.Time,
		EndedAt:            row.EndedAt.Time,
		DurationSeconds:    row.DurationSeconds.Float64,
		AudioPath:          row.AudioPath.String,
		VideoPath:          row.VideoPath.String,
		ProcessingStatus:   row.ProcessingStatus,
		ProcessingProgress: int(row.ProcessingProgress),
		CurrentStep:        row.CurrentStep.String,
		ErrorMessage:       row.ErrorMessage.String,
		CreatedAt:          row.CreatedAt.Time,
		UpdatedAt:          row.UpdatedAt.Time,
	}
}

func decisionFromRow(row sqlc.MeetingDecision) MeetingDecision {
	return MeetingDecision{
		ID:               uuid.UUID(row.ID.Bytes),
		MeetingID:        uuid.UUID(row.MeetingID.Bytes),
		Decision:         row.Decision,
		TimestampSeconds: row.TimestampSeconds,
		CreatedAt:        row.CreatedAt.Time,
	}
}

func actionItemFromRow(row sqlc.MeetingActionItem) MeetingActionItem {
	return MeetingActionItem{
		ID:               uuid.UUID(row.ID.Bytes),
		MeetingID:        uuid.UUID(row.MeetingID.Bytes),
		Task:             row.Task,
		Assignee:         row.Assignee.String,
		TimestampSeconds: row.TimestampSeconds,
		Completed:        row.Completed,
		CreatedAt:        row.CreatedAt.Time,
	}
}

// ---- Participants ----

func (r *meetingRepository) CreateMeetingParticipant(ctx context.Context, p MeetingParticipant) (MeetingParticipant, error) {
	row, err := r.q.CreateMeetingParticipant(ctx, sqlc.CreateMeetingParticipantParams{
		MeetingID: pgtype.UUID{Bytes: p.MeetingID, Valid: true},
		Name:      p.Name,
		Email:     pgtype.Text{String: p.Email, Valid: p.Email != ""},
		Role:      p.Role,
		JoinedAt:  pgtype.Timestamptz{Time: p.JoinedAt, Valid: !p.JoinedAt.IsZero()},
		LeftAt:    pgtype.Timestamptz{Time: p.LeftAt, Valid: !p.LeftAt.IsZero()},
	})
	if err != nil {
		return MeetingParticipant{}, err
	}
	return participantFromRow(row), nil
}

func (r *meetingRepository) GetMeetingParticipant(ctx context.Context, id uuid.UUID) (MeetingParticipant, error) {
	row, err := r.q.GetMeetingParticipant(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return MeetingParticipant{}, err
	}
	return participantFromRow(row), nil
}

func (r *meetingRepository) ListMeetingParticipants(ctx context.Context, meetingID uuid.UUID) ([]MeetingParticipant, error) {
	rows, err := r.q.ListMeetingParticipants(ctx, pgtype.UUID{Bytes: meetingID, Valid: true})
	if err != nil {
		return nil, err
	}
	participants := make([]MeetingParticipant, len(rows))
	for i, row := range rows {
		participants[i] = participantFromRow(row)
	}
	return participants, nil
}

func (r *meetingRepository) DeleteMeetingParticipant(ctx context.Context, id uuid.UUID) error {
	return r.q.DeleteMeetingParticipant(ctx, pgtype.UUID{Bytes: id, Valid: true})
}

func (r *meetingRepository) DeleteMeetingParticipants(ctx context.Context, meetingID uuid.UUID) error {
	return r.q.DeleteMeetingParticipants(ctx, pgtype.UUID{Bytes: meetingID, Valid: true})
}

func participantFromRow(row sqlc.MeetingParticipant) MeetingParticipant {
	return MeetingParticipant{
		ID:        uuid.UUID(row.ID.Bytes),
		MeetingID: uuid.UUID(row.MeetingID.Bytes),
		Name:      row.Name,
		Email:     row.Email.String,
		Role:      row.Role,
		JoinedAt:  row.JoinedAt.Time,
		LeftAt:    row.LeftAt.Time,
		CreatedAt: row.CreatedAt.Time,
	}
}
