package services

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"example.com/internal/repository"
	"github.com/google/uuid"
)

type transcriptPersistenceRepo struct {
	segments  []repository.TranscriptSegment
	createErr error
	created   int
}

func (r *transcriptPersistenceRepo) CreateTranscriptSegment(_ context.Context, segment repository.TranscriptSegment) (repository.TranscriptSegment, error) {
	if r.createErr != nil {
		return repository.TranscriptSegment{}, r.createErr
	}
	r.created++
	r.segments = append(r.segments, segment)
	return segment, nil
}

func (*transcriptPersistenceRepo) GetTranscriptSegment(context.Context, uuid.UUID) (repository.TranscriptSegment, error) {
	return repository.TranscriptSegment{}, nil
}

func (r *transcriptPersistenceRepo) ListTranscriptSegments(context.Context, uuid.UUID) ([]repository.TranscriptSegment, error) {
	return r.segments, nil
}

func (*transcriptPersistenceRepo) UpdateTranscriptSegment(context.Context, repository.TranscriptSegment) (repository.TranscriptSegment, error) {
	return repository.TranscriptSegment{}, nil
}

func (*transcriptPersistenceRepo) UpdateTranscriptSpeaker(context.Context, repository.UpdateSpeakerParams) error {
	return nil
}

func (*transcriptPersistenceRepo) DeleteTranscriptSegment(context.Context, uuid.UUID) error {
	return nil
}

func (*transcriptPersistenceRepo) DeleteTranscriptSegmentsByMeeting(context.Context, uuid.UUID) error {
	return nil
}

func writeTranscriptFile(t *testing.T, meetingID uuid.UUID, segments []MergedSegment) {
	t.Helper()
	if err := os.MkdirAll("transcripts", 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(segments)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("transcripts", meetingID.String()+"_transcript.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRetryTranscriptPersistenceAddsOnlyMissingSegments(t *testing.T) {
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalDir); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})

	meetingID := uuid.New()
	writeTranscriptFile(t, meetingID, []MergedSegment{
		{Start: 1, End: 2, SpeakerID: "SPEAKER_00", Speaker: "Alice", Text: "Already saved"},
		{Start: 3, End: 4, SpeakerID: "SPEAKER_01", Speaker: "Bob", Text: "Missing segment"},
	})
	repo := &transcriptPersistenceRepo{
		segments: []repository.TranscriptSegment{
			{MeetingID: meetingID, StartTime: 1, EndTime: 2, SpeakerID: "SPEAKER_00", Speaker: "Renamed speaker", Text: "Edited in database"},
		},
	}
	service := &transcribeService{transcriptRepo: repo}

	transcript, err := service.GenerateTranscriptFromLocalFile(context.Background(), meetingID)
	if err != nil {
		t.Fatalf("GenerateTranscriptFromLocalFile() error = %v", err)
	}
	if err := service.persistTranscriptSegments(context.Background(), meetingID, transcript); err != nil {
		t.Fatalf("persistTranscriptSegments() error = %v", err)
	}
	if repo.created != 1 {
		t.Fatalf("created %d segments, want 1", repo.created)
	}
	if len(repo.segments) != 2 || repo.segments[1].Text != "Missing segment" {
		t.Fatalf("persisted segments = %#v, want the existing and missing segments", repo.segments)
	}
}

func TestRetryTranscriptPersistenceReturnsInsertError(t *testing.T) {
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalDir); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})

	meetingID := uuid.New()
	writeTranscriptFile(t, meetingID, []MergedSegment{
		{Start: 1, End: 2, SpeakerID: "SPEAKER_00", Speaker: "Alice", Text: "Unable to save"},
	})
	insertErr := errors.New("database unavailable")
	service := &transcribeService{transcriptRepo: &transcriptPersistenceRepo{createErr: insertErr}}

	transcript, err := service.GenerateTranscriptFromLocalFile(context.Background(), meetingID)
	if err != nil {
		t.Fatalf("GenerateTranscriptFromLocalFile() error = %v", err)
	}
	if err := service.persistTranscriptSegments(context.Background(), meetingID, transcript); !errors.Is(err, insertErr) {
		t.Fatalf("persistTranscriptSegments() error = %v, want %v", err, insertErr)
	}
}

func TestUpdateSpeakerNamesOnlyUpdatesTranscriptCacheBySpeakerID(t *testing.T) {
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalDir); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})

	meetingID := uuid.New()
	writeTranscriptFile(t, meetingID, []MergedSegment{
		{Start: 1, End: 2, SpeakerID: "SPEAKER_00", Speaker: "SPEAKER_00", Text: "Hello"},
	})
	service := &transcribeService{transcriptRepo: &transcriptPersistenceRepo{}}

	if err := service.UpdateSpeakerNamesOnly(context.Background(), meetingID, map[string]string{
		"SPEAKER_00": "Alice",
	}); err != nil {
		t.Fatalf("UpdateSpeakerNamesOnly() error = %v", err)
	}
	transcript, err := service.GenerateTranscriptFromLocalFile(context.Background(), meetingID)
	if err != nil {
		t.Fatalf("GenerateTranscriptFromLocalFile() error = %v", err)
	}
	if transcript[0].SpeakerID != "SPEAKER_00" || transcript[0].Speaker != "Alice" {
		t.Fatalf("updated transcript segment = %#v, want stable speaker ID and name Alice", transcript[0])
	}
}

func TestOptionalSpeakerNameRejectsDiarizationLabels(t *testing.T) {
	for _, name := range []string{"SPEAKER_05", "speaker_05", "  SPEAKER_02  "} {
		if got := optionalSpeakerName(name); got != nil {
			t.Errorf("optionalSpeakerName(%q) = %q, want nil", name, *got)
		}
	}

	got := optionalSpeakerName("  Alice Smith  ")
	if got == nil || *got != "Alice Smith" {
		t.Fatalf("optionalSpeakerName() = %v, want trimmed human name", got)
	}
}
