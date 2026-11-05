package services

import (
	"testing"

	"example.com/internal/repository"
	"github.com/google/uuid"
)

func TestFirstUnusedSpeakerMatchSkipsAssignedProfiles(t *testing.T) {
	alice := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	bob := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	carol := uuid.MustParse("33333333-3333-3333-3333-333333333333")

	matches := []repository.SpeakerEmbeddingMatch{
		{SpeakerProfileID: alice, CosineDistance: 0.10},
		{SpeakerProfileID: alice, CosineDistance: 0.12},
		{SpeakerProfileID: bob, CosineDistance: 0.18},
		{SpeakerProfileID: carol, CosineDistance: 0.40},
	}
	used := map[uuid.UUID]struct{}{alice: {}}

	got, ok := firstUnusedSpeakerMatch(matches, used, 0.25)
	if !ok {
		t.Fatal("expected an unused in-threshold match")
	}
	if got != bob {
		t.Fatalf("matched profile = %s, want Bob", got)
	}
}

func TestFirstUnusedSpeakerMatchCreatesNewWhenAssignedOrTooFar(t *testing.T) {
	alice := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	bob := uuid.MustParse("22222222-2222-2222-2222-222222222222")

	matches := []repository.SpeakerEmbeddingMatch{
		{SpeakerProfileID: alice, CosineDistance: 0.10},
		{SpeakerProfileID: bob, CosineDistance: 0.40},
	}
	used := map[uuid.UUID]struct{}{alice: {}}

	if _, ok := firstUnusedSpeakerMatch(matches, used, 0.25); ok {
		t.Fatal("expected no match when the only close profile is already used")
	}
}

func TestMeetingSpeakerProfileIDsIgnoresUnassigned(t *testing.T) {
	alice := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	speakers := []repository.MeetingSpeaker{
		{SpeakerProfileID: &alice},
		{SpeakerProfileID: nil},
	}

	used := meetingSpeakerProfileIDs(speakers)
	if _, ok := used[alice]; !ok {
		t.Fatal("expected Alice's profile to be marked used")
	}
	if len(used) != 1 {
		t.Fatalf("used profile count = %d, want 1", len(used))
	}
}

func TestIsValidDisplayNameRejectsSpeakerLabels(t *testing.T) {
	for _, name := range []string{"", "   ", "SPEAKER_00", "speaker_05", "  SPEAKER_02  "} {
		if isValidDisplayName(name) {
			t.Errorf("isValidDisplayName(%q) = true, want false", name)
		}
	}
	if !isValidDisplayName("  Alice Smith  ") {
		t.Fatal("isValidDisplayName() rejected a human name")
	}
}
