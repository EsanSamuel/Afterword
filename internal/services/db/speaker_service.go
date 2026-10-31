package services

import (
	"context"

	"github.com/google/uuid"

	"example.com/internal/repository"
)

type SpeakerService struct {
	repo repository.SpeakerRepository
}

func NewSpeakerService(repo repository.SpeakerRepository) *SpeakerService {
	return &SpeakerService{repo: repo}
}

// ---- Speaker Profiles ----

func (s *SpeakerService) CreateSpeakerProfile(ctx context.Context, params repository.CreateSpeakerProfileParams) (repository.SpeakerProfile, error) {
	return s.repo.CreateSpeakerProfile(ctx, params)
}

func (s *SpeakerService) GetSpeakerProfile(ctx context.Context, id, organizationID uuid.UUID) (repository.SpeakerProfile, error) {
	return s.repo.GetSpeakerProfile(ctx, id, organizationID)
}

func (s *SpeakerService) ListSpeakerProfilesByOrganization(ctx context.Context, organizationID uuid.UUID) ([]repository.SpeakerProfile, error) {
	return s.repo.ListSpeakerProfilesByOrganization(ctx, organizationID)
}

func (s *SpeakerService) UpdateSpeakerProfileName(ctx context.Context, params repository.UpdateSpeakerProfileNameParams) (repository.SpeakerProfile, error) {
	return s.repo.UpdateSpeakerProfileName(ctx, params)
}

func (s *SpeakerService) ConfirmSpeakerProfile(ctx context.Context, id, organizationID uuid.UUID) (repository.SpeakerProfile, error) {
	return s.repo.ConfirmSpeakerProfile(ctx, id, organizationID)
}

// ---- Speaker Embeddings ----

func (s *SpeakerService) InsertSpeakerEmbedding(ctx context.Context, params repository.InsertSpeakerEmbeddingParams) (repository.SpeakerEmbedding, error) {
	return s.repo.InsertSpeakerEmbedding(ctx, params)
}

func (s *SpeakerService) GetSpeakerEmbedding(ctx context.Context, id, organizationID uuid.UUID) (repository.SpeakerEmbedding, error) {
	return s.repo.GetSpeakerEmbedding(ctx, id, organizationID)
}

func (s *SpeakerService) ListSpeakerEmbeddingsByProfile(ctx context.Context, profileID, organizationID uuid.UUID) ([]repository.SpeakerEmbedding, error) {
	return s.repo.ListSpeakerEmbeddingsByProfile(ctx, profileID, organizationID)
}

func (s *SpeakerService) FindClosestSpeakerEmbeddings(ctx context.Context, params repository.FindClosestSpeakerEmbeddingsParams) ([]repository.SpeakerEmbeddingMatch, error) {
	return s.repo.FindClosestSpeakerEmbeddings(ctx, params)
}

func (s *SpeakerService) DeleteSpeakerEmbedding(ctx context.Context, id, organizationID uuid.UUID) error {
	return s.repo.DeleteSpeakerEmbedding(ctx, id, organizationID)
}

func (s *SpeakerService) DeleteSpeakerProfile(ctx context.Context, id, organizationID uuid.UUID) error {
	return s.repo.DeleteSpeakerProfile(ctx, id, organizationID)
}

// ---- Meeting Speakers ----

func (s *SpeakerService) UpsertMeetingSpeaker(ctx context.Context, params repository.UpsertMeetingSpeakerParams) (repository.MeetingSpeaker, error) {
	return s.repo.UpsertMeetingSpeaker(ctx, params)
}

func (s *SpeakerService) GetMeetingSpeaker(ctx context.Context, meetingID uuid.UUID, diarizationLabel string) (repository.MeetingSpeaker, error) {
	return s.repo.GetMeetingSpeaker(ctx, meetingID, diarizationLabel)
}

func (s *SpeakerService) ListMeetingSpeakers(ctx context.Context, meetingID, organizationID uuid.UUID) ([]repository.MeetingSpeaker, error) {
	return s.repo.ListMeetingSpeakers(ctx, meetingID, organizationID)
}

func (s *SpeakerService) ConfirmMeetingSpeaker(ctx context.Context, id, organizationID uuid.UUID) (repository.MeetingSpeaker, error) {
	return s.repo.ConfirmMeetingSpeaker(ctx, id, organizationID)
}
