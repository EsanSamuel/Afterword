package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	pgvector "github.com/pgvector/pgvector-go"

	"example.com/internal/db/sqlc"
)

// -----------------------------------------------------------------------------
// Models
// -----------------------------------------------------------------------------

type SpeakerProfile struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	DisplayName    *string   `json:"display_name,omitempty"`
	IdentityStatus string    `json:"identity_status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type SpeakerEmbedding struct {
	ID                   uuid.UUID  `json:"id"`
	OrganizationID       uuid.UUID  `json:"organization_id"`
	SpeakerProfileID     uuid.UUID  `json:"speaker_profile_id"`
	MeetingID            *uuid.UUID `json:"meeting_id,omitempty"`
	ModelName            string     `json:"model_name"`
	ModelVersion         string     `json:"model_version"`
	Dimensions           int32      `json:"dimensions"`
	Embedding            string     `json:"embedding,omitempty"`
	AudioDurationSeconds *float32   `json:"audio_duration_seconds,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
}

type MeetingSpeaker struct {
	ID               uuid.UUID  `json:"id"`
	MeetingID        uuid.UUID  `json:"meeting_id"`
	OrganizationID   uuid.UUID  `json:"organization_id"`
	SpeakerProfileID *uuid.UUID `json:"speaker_profile_id,omitempty"`
	DiarizationLabel string     `json:"diarization_label"`
	MatchStatus      string     `json:"match_status"`
	CreatedAt        time.Time  `json:"created_at"`
}

type SpeakerEmbeddingMatch struct {
	EmbeddingID      uuid.UUID `json:"embedding_id"`
	SpeakerProfileID uuid.UUID `json:"speaker_profile_id"`
	ModelName        string    `json:"model_name"`
	ModelVersion     string    `json:"model_version"`
	CosineDistance   float64   `json:"cosine_distance"`
}

// -----------------------------------------------------------------------------
// Parameters
// -----------------------------------------------------------------------------

type CreateSpeakerProfileParams struct {
	OrganizationID uuid.UUID
	DisplayName    *string
}

type UpdateSpeakerProfileNameParams struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	DisplayName    *string
}

type InsertSpeakerEmbeddingParams struct {
	OrganizationID       uuid.UUID
	SpeakerProfileID     uuid.UUID
	MeetingID            *uuid.UUID
	ModelName            string
	ModelVersion         string
	Embedding            []float32
	AudioDurationSeconds *float32
}

type FindClosestSpeakerEmbeddingsParams struct {
	OrganizationID uuid.UUID
	ModelName      string
	Embedding      []float32
	Limit          int32
}

type UpsertMeetingSpeakerParams struct {
	MeetingID        uuid.UUID
	OrganizationID   uuid.UUID
	DiarizationLabel string
	SpeakerProfileID *uuid.UUID
	MatchStatus      string
}

// -----------------------------------------------------------------------------
// Interface
// -----------------------------------------------------------------------------

type SpeakerRepository interface {
	WithTx(tx pgx.Tx) SpeakerRepository
	CreateSpeakerProfile(ctx context.Context, params CreateSpeakerProfileParams) (SpeakerProfile, error)
	GetSpeakerProfile(ctx context.Context, id, organizationID uuid.UUID) (SpeakerProfile, error)
	ListSpeakerProfilesByOrganization(ctx context.Context, organizationID uuid.UUID) ([]SpeakerProfile, error)
	UpdateSpeakerProfileName(ctx context.Context, params UpdateSpeakerProfileNameParams) (SpeakerProfile, error)
	ConfirmSpeakerProfile(ctx context.Context, id, organizationID uuid.UUID) (SpeakerProfile, error)
	InsertSpeakerEmbedding(ctx context.Context, params InsertSpeakerEmbeddingParams) (SpeakerEmbedding, error)
	GetSpeakerEmbedding(ctx context.Context, id, organizationID uuid.UUID) (SpeakerEmbedding, error)
	ListSpeakerEmbeddingsByProfile(ctx context.Context, profileID, organizationID uuid.UUID) ([]SpeakerEmbedding, error)
	FindClosestSpeakerEmbeddings(ctx context.Context, params FindClosestSpeakerEmbeddingsParams) ([]SpeakerEmbeddingMatch, error)
	DeleteSpeakerEmbedding(ctx context.Context, id, organizationID uuid.UUID) error
	DeleteSpeakerProfile(ctx context.Context, id, organizationID uuid.UUID) error
	UpsertMeetingSpeaker(ctx context.Context, params UpsertMeetingSpeakerParams) (MeetingSpeaker, error)
	GetMeetingSpeaker(ctx context.Context, meetingID uuid.UUID, diarizationLabel string) (MeetingSpeaker, error)
	ListMeetingSpeakers(ctx context.Context, meetingID, organizationID uuid.UUID) ([]MeetingSpeaker, error)
	ConfirmMeetingSpeaker(ctx context.Context, id, organizationID uuid.UUID) (MeetingSpeaker, error)
}

// -----------------------------------------------------------------------------
// Repository
// -----------------------------------------------------------------------------

type speakerRepository struct {
	queries *sqlc.Queries
	pool    *pgxpool.Pool
}

func NewSpeakerRepository(pool *pgxpool.Pool) SpeakerRepository {
	return &speakerRepository{
		queries: sqlc.New(pool),
		pool:    pool,
	}
}

func (r *speakerRepository) WithTx(tx pgx.Tx) SpeakerRepository {
	return &speakerRepository{
		queries: r.queries.WithTx(tx),
		pool:    r.pool,
	}
}

// -----------------------------------------------------------------------------
// Conversion helpers
// -----------------------------------------------------------------------------

func toPGUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{
		Bytes: id,
		Valid: true,
	}
}

func toNullablePGUUID(id *uuid.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{Valid: false}
	}
	return toPGUUID(*id)
}

func fromPGUUID(id pgtype.UUID) uuid.UUID {
	return uuid.UUID(id.Bytes)
}

func fromNullablePGUUID(id pgtype.UUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}

	result := uuid.UUID(id.Bytes)
	return &result
}

func toNullableText(value *string) pgtype.Text {
	if value == nil {
		return pgtype.Text{Valid: false}
	}

	return pgtype.Text{
		String: *value,
		Valid:  true,
	}
}

func fromNullableText(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}

	result := value.String
	return &result
}

func toNullableFloat4(value *float32) pgtype.Float4 {
	if value == nil {
		return pgtype.Float4{Valid: false}
	}

	return pgtype.Float4{
		Float32: *value,
		Valid:   true,
	}
}

func fromNullableFloat4(value pgtype.Float4) *float32 {
	if !value.Valid {
		return nil
	}

	result := value.Float32
	return &result
}

func mapSpeakerProfile(profile sqlc.SpeakerProfile) SpeakerProfile {
	return SpeakerProfile{
		ID:             fromPGUUID(profile.ID),
		OrganizationID: fromPGUUID(profile.OrganizationID),
		DisplayName:    fromNullableText(profile.DisplayName),
		IdentityStatus: profile.IdentityStatus,
		CreatedAt:      profile.CreatedAt.Time,
		UpdatedAt:      profile.UpdatedAt.Time,
	}
}

func mapMeetingSpeaker(speaker sqlc.MeetingSpeaker) MeetingSpeaker {
	return MeetingSpeaker{
		ID:               fromPGUUID(speaker.ID),
		MeetingID:        fromPGUUID(speaker.MeetingID),
		OrganizationID:   fromPGUUID(speaker.OrganizationID),
		SpeakerProfileID: fromNullablePGUUID(speaker.SpeakerProfileID),
		DiarizationLabel: speaker.DiarizationLabel,
		MatchStatus:      speaker.MatchStatus,
		CreatedAt:        speaker.CreatedAt.Time,
	}
}

// -----------------------------------------------------------------------------
// Speaker profiles
// -----------------------------------------------------------------------------

func (r *speakerRepository) CreateSpeakerProfile(
	ctx context.Context,
	params CreateSpeakerProfileParams,
) (SpeakerProfile, error) {
	profile, err := r.queries.CreateSpeakerProfile(
		ctx,
		sqlc.CreateSpeakerProfileParams{
			OrganizationID: toPGUUID(params.OrganizationID),
			DisplayName:    toNullableText(params.DisplayName),
		},
	)
	if err != nil {
		return SpeakerProfile{}, err
	}

	return mapSpeakerProfile(profile), nil
}

func (r *speakerRepository) GetSpeakerProfile(
	ctx context.Context,
	id, organizationID uuid.UUID,
) (SpeakerProfile, error) {
	profile, err := r.queries.GetSpeakerProfile(
		ctx,
		sqlc.GetSpeakerProfileParams{
			ID:             toPGUUID(id),
			OrganizationID: toPGUUID(organizationID),
		},
	)
	if err != nil {
		return SpeakerProfile{}, err
	}

	return mapSpeakerProfile(profile), nil
}

func (r *speakerRepository) ListSpeakerProfilesByOrganization(
	ctx context.Context,
	organizationID uuid.UUID,
) ([]SpeakerProfile, error) {
	rows, err := r.queries.ListSpeakerProfilesByOrganization(
		ctx,
		toPGUUID(organizationID),
	)
	if err != nil {
		return nil, err
	}

	profiles := make([]SpeakerProfile, 0, len(rows))
	for _, row := range rows {
		profiles = append(profiles, mapSpeakerProfile(row))
	}

	return profiles, nil
}

func (r *speakerRepository) UpdateSpeakerProfileName(
	ctx context.Context,
	params UpdateSpeakerProfileNameParams,
) (SpeakerProfile, error) {
	profile, err := r.queries.UpdateSpeakerProfileName(
		ctx,
		sqlc.UpdateSpeakerProfileNameParams{
			ID:             toPGUUID(params.ID),
			OrganizationID: toPGUUID(params.OrganizationID),
			DisplayName:    toNullableText(params.DisplayName),
		},
	)
	if err != nil {
		return SpeakerProfile{}, err
	}

	return mapSpeakerProfile(profile), nil
}

func (r *speakerRepository) ConfirmSpeakerProfile(
	ctx context.Context,
	id, organizationID uuid.UUID,
) (SpeakerProfile, error) {
	profile, err := r.queries.ConfirmSpeakerProfile(
		ctx,
		sqlc.ConfirmSpeakerProfileParams{
			ID:             toPGUUID(id),
			OrganizationID: toPGUUID(organizationID),
		},
	)
	if err != nil {
		return SpeakerProfile{}, err
	}

	return mapSpeakerProfile(profile), nil
}

// -----------------------------------------------------------------------------
// Voice embeddings
// -----------------------------------------------------------------------------

func mapEmbedding(
	id pgtype.UUID,
	organizationID pgtype.UUID,
	profileID pgtype.UUID,
	meetingID pgtype.UUID,
	modelName string,
	modelVersion string,
	dimensions int32,
	embedding string,
	duration pgtype.Float4,
	createdAt pgtype.Timestamptz,
) SpeakerEmbedding {
	return SpeakerEmbedding{
		ID:                   fromPGUUID(id),
		OrganizationID:       fromPGUUID(organizationID),
		SpeakerProfileID:     fromPGUUID(profileID),
		MeetingID:            fromNullablePGUUID(meetingID),
		ModelName:            modelName,
		ModelVersion:         modelVersion,
		Dimensions:           dimensions,
		Embedding:            embedding,
		AudioDurationSeconds: fromNullableFloat4(duration),
		CreatedAt:            createdAt.Time,
	}
}

func (r *speakerRepository) InsertSpeakerEmbedding(
	ctx context.Context,
	params InsertSpeakerEmbeddingParams,
) (SpeakerEmbedding, error) {
	if len(params.Embedding) != 192 {
		return SpeakerEmbedding{}, fmt.Errorf(
			"invalid embedding dimensions: expected 192, got %d",
			len(params.Embedding),
		)
	}

	row, err := r.queries.InsertSpeakerEmbedding(
		ctx,
		sqlc.InsertSpeakerEmbeddingParams{
			OrganizationID:       toPGUUID(params.OrganizationID),
			SpeakerProfileID:     toPGUUID(params.SpeakerProfileID),
			MeetingID:            toNullablePGUUID(params.MeetingID),
			ModelName:            params.ModelName,
			ModelVersion:         params.ModelVersion,
			Column6:              pgvector.NewVector(params.Embedding),
			AudioDurationSeconds: toNullableFloat4(params.AudioDurationSeconds),
		},
	)
	if err != nil {
		return SpeakerEmbedding{}, err
	}

	return mapEmbedding(
		row.ID,
		row.OrganizationID,
		row.SpeakerProfileID,
		row.MeetingID,
		row.ModelName,
		row.ModelVersion,
		row.Dimensions,
		row.Embedding,
		row.AudioDurationSeconds,
		row.CreatedAt,
	), nil
}

func (r *speakerRepository) GetSpeakerEmbedding(
	ctx context.Context,
	id, organizationID uuid.UUID,
) (SpeakerEmbedding, error) {
	row, err := r.queries.GetSpeakerEmbedding(
		ctx,
		sqlc.GetSpeakerEmbeddingParams{
			ID:             toPGUUID(id),
			OrganizationID: toPGUUID(organizationID),
		},
	)
	if err != nil {
		return SpeakerEmbedding{}, err
	}

	return mapEmbedding(
		row.ID,
		row.OrganizationID,
		row.SpeakerProfileID,
		row.MeetingID,
		row.ModelName,
		row.ModelVersion,
		row.Dimensions,
		row.Embedding,
		row.AudioDurationSeconds,
		row.CreatedAt,
	), nil
}

func (r *speakerRepository) ListSpeakerEmbeddingsByProfile(
	ctx context.Context,
	profileID, organizationID uuid.UUID,
) ([]SpeakerEmbedding, error) {
	rows, err := r.queries.ListSpeakerEmbeddingsByProfile(
		ctx,
		sqlc.ListSpeakerEmbeddingsByProfileParams{
			SpeakerProfileID: toPGUUID(profileID),
			OrganizationID:   toPGUUID(organizationID),
		},
	)
	if err != nil {
		return nil, err
	}

	embeddings := make([]SpeakerEmbedding, 0, len(rows))
	for _, row := range rows {
		embeddings = append(embeddings, mapEmbedding(
			row.ID,
			row.OrganizationID,
			row.SpeakerProfileID,
			row.MeetingID,
			row.ModelName,
			row.ModelVersion,
			row.Dimensions,
			row.Embedding,
			row.AudioDurationSeconds,
			row.CreatedAt,
		))
	}

	return embeddings, nil
}

func (r *speakerRepository) FindClosestSpeakerEmbeddings(
	ctx context.Context,
	params FindClosestSpeakerEmbeddingsParams,
) ([]SpeakerEmbeddingMatch, error) {
	if len(params.Embedding) != 192 {
		return nil, fmt.Errorf(
			"invalid embedding dimensions: expected 192, got %d",
			len(params.Embedding),
		)
	}

	if params.Limit <= 0 {
		params.Limit = 5
	}

	rows, err := r.queries.FindClosestSpeakerEmbeddings(
		ctx,
		sqlc.FindClosestSpeakerEmbeddingsParams{
			Column1:        pgvector.NewVector(params.Embedding),
			OrganizationID: toPGUUID(params.OrganizationID),
			ModelName:      params.ModelName,
			Limit:          params.Limit,
		},
	)
	if err != nil {
		return nil, err
	}

	matches := make([]SpeakerEmbeddingMatch, 0, len(rows))
	for _, row := range rows {
		distance, ok := row.CosineDistance.(float64)
		if !ok {
			return nil, fmt.Errorf(
				"unexpected cosine distance type: %T",
				row.CosineDistance,
			)
		}

		matches = append(matches, SpeakerEmbeddingMatch{
			EmbeddingID:      fromPGUUID(row.EmbeddingID),
			SpeakerProfileID: fromPGUUID(row.SpeakerProfileID),
			ModelName:        row.ModelName,
			ModelVersion:     row.ModelVersion,
			CosineDistance:   distance,
		})
	}

	return matches, nil
}

func (r *speakerRepository) DeleteSpeakerEmbedding(
	ctx context.Context,
	id, organizationID uuid.UUID,
) error {
	_, err := r.queries.DeleteSpeakerEmbedding(
		ctx,
		sqlc.DeleteSpeakerEmbeddingParams{
			ID:             toPGUUID(id),
			OrganizationID: toPGUUID(organizationID),
		},
	)
	return err
}

func (r *speakerRepository) DeleteSpeakerProfile(
	ctx context.Context,
	id, organizationID uuid.UUID,
) error {
	_, err := r.queries.DeleteSpeakerProfile(
		ctx,
		sqlc.DeleteSpeakerProfileParams{
			ID:             toPGUUID(id),
			OrganizationID: toPGUUID(organizationID),
		},
	)
	return err
}

// -----------------------------------------------------------------------------
// Meeting-local speakers
// -----------------------------------------------------------------------------

func (r *speakerRepository) UpsertMeetingSpeaker(
	ctx context.Context,
	params UpsertMeetingSpeakerParams,
) (MeetingSpeaker, error) {
	row, err := r.queries.UpsertMeetingSpeaker(
		ctx,
		sqlc.UpsertMeetingSpeakerParams{
			MeetingID:        toPGUUID(params.MeetingID),
			OrganizationID:   toPGUUID(params.OrganizationID),
			DiarizationLabel: params.DiarizationLabel,
			SpeakerProfileID: toNullablePGUUID(params.SpeakerProfileID),
			MatchStatus:      params.MatchStatus,
		},
	)
	if err != nil {
		return MeetingSpeaker{}, err
	}

	return mapMeetingSpeaker(row), nil
}

func (r *speakerRepository) GetMeetingSpeaker(
	ctx context.Context,
	meetingID uuid.UUID,
	diarizationLabel string,
) (MeetingSpeaker, error) {
	row, err := r.queries.GetMeetingSpeaker(
		ctx,
		sqlc.GetMeetingSpeakerParams{
			MeetingID:        toPGUUID(meetingID),
			DiarizationLabel: diarizationLabel,
		},
	)
	if err != nil {
		return MeetingSpeaker{}, err
	}

	return mapMeetingSpeaker(row), nil
}

func (r *speakerRepository) ListMeetingSpeakers(
	ctx context.Context,
	meetingID, organizationID uuid.UUID,
) ([]MeetingSpeaker, error) {
	rows, err := r.queries.ListMeetingSpeakers(
		ctx,
		sqlc.ListMeetingSpeakersParams{
			MeetingID:      toPGUUID(meetingID),
			OrganizationID: toPGUUID(organizationID),
		},
	)
	if err != nil {
		return nil, err
	}

	speakers := make([]MeetingSpeaker, 0, len(rows))
	for _, row := range rows {
		speakers = append(speakers, mapMeetingSpeaker(row))
	}

	return speakers, nil
}

func (r *speakerRepository) ConfirmMeetingSpeaker(
	ctx context.Context,
	id, organizationID uuid.UUID,
) (MeetingSpeaker, error) {
	row, err := r.queries.ConfirmMeetingSpeaker(
		ctx,
		sqlc.ConfirmMeetingSpeakerParams{
			ID:             toPGUUID(id),
			OrganizationID: toPGUUID(organizationID),
		},
	)
	if err != nil {
		return MeetingSpeaker{}, err
	}

	return mapMeetingSpeaker(row), nil
}

// Compile-time interface check.
var _ SpeakerRepository = (*speakerRepository)(nil)
