package rag

import (
	"testing"

	"example.com/internal/repository"
	"github.com/google/uuid"
)

func TestChunkTranscript(t *testing.T) {
	id := uuid.New()
	segments := []repository.TranscriptSegment{
		{MeetingID: id, StartTime: 0, EndTime: 1, Speaker: "A", Text: "  first   turn "},
		{MeetingID: id, StartTime: 1, EndTime: 2, Speaker: "B", Text: "second turn"},
		{MeetingID: id, StartTime: 2, EndTime: 3, Speaker: "A", Text: "third turn"},
	}
	chunks, err := ChunkTranscript(id, segments, ChunkOptions{MaxRunes: 30, OverlapSegments: 1})
	if err != nil || len(chunks) != 2 {
		t.Fatalf("chunks=%v err=%v", chunks, err)
	}
	if chunks[0].Text != "A: first turn\nB: second turn" || chunks[1].Start != 1 || chunks[1].End != 3 || chunks[1].Index != 1 {
		t.Fatalf("unexpected chunks: %+v", chunks)
	}
	if chunks[0].Segments[0].Text != segments[0].Text {
		t.Fatal("original text lost")
	}
}

func TestChunkTranscriptEdgeCases(t *testing.T) {
	id := uuid.New()
	if _, err := ChunkTranscript(id, nil, ChunkOptions{}); err == nil {
		t.Fatal("expected invalid options")
	}
	if _, err := ChunkTranscript(id, []repository.TranscriptSegment{{MeetingID: uuid.New()}}, ChunkOptions{MaxRunes: 1}); err == nil {
		t.Fatal("expected meeting mismatch")
	}
	chunks, err := ChunkTranscript(id, []repository.TranscriptSegment{{MeetingID: id, Text: "  "}, {MeetingID: id, Text: "long turn"}}, ChunkOptions{MaxRunes: 1, OverlapSegments: 10})
	if err != nil || len(chunks) != 1 || chunks[0].Text != "long turn" {
		t.Fatalf("chunks=%v err=%v", chunks, err)
	}
}
