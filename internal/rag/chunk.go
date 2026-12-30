// Package rag provides meeting content preparation for retrieval.
package rag

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"example.com/internal/repository"
	"github.com/google/uuid"
)

// ChunkOptions controls the target size and overlap in whole transcript segments.
type ChunkOptions struct {
	MaxRunes        int
	OverlapSegments int
}

// TranscriptChunk retains the original segments for attribution and navigation.
type TranscriptChunk struct {
	MeetingID  uuid.UUID
	Index      int
	SourceType string
	Start      float64
	End        float64
	Text       string
	Segments   []repository.TranscriptSegment
}

// ChunkTranscript groups ordered segments without splitting a speaker turn.
// An individual segment larger than MaxRunes is emitted intact.
func ChunkTranscript(meetingID uuid.UUID, segments []repository.TranscriptSegment, opts ChunkOptions) ([]TranscriptChunk, error) {
	if opts.MaxRunes <= 0 || opts.OverlapSegments < 0 {
		return nil, fmt.Errorf("invalid chunk options")
	}
	clean := make([]repository.TranscriptSegment, 0, len(segments))
	for _, segment := range segments {
		if segment.MeetingID != meetingID {
			return nil, fmt.Errorf("segment meeting does not match")
		}
		if strings.TrimSpace(segment.Text) != "" {
			clean = append(clean, segment)
		}
	}
	var chunks []TranscriptChunk
	for start := 0; start < len(clean); {
		end, size := start, 0
		var lines []string
		for end < len(clean) {
			segment := clean[end]
			line := strings.Join(strings.Fields(segment.Text), " ")
			if segment.Speaker != "" {
				line = segment.Speaker + ": " + line
			}
			n := utf8.RuneCountInString(line)
			if end > start && size+1+n > opts.MaxRunes {
				break
			}
			if end > start {
				size++
			}
			size += n
			lines = append(lines, line)
			end++
		}
		copied := append([]repository.TranscriptSegment(nil), clean[start:end]...)
		chunks = append(chunks, TranscriptChunk{MeetingID: meetingID, Index: len(chunks), SourceType: "transcript", Start: copied[0].StartTime, End: copied[len(copied)-1].EndTime, Text: strings.Join(lines, "\n"), Segments: copied})
		if end == len(clean) {
			break
		}
		next := end - opts.OverlapSegments
		if next <= start {
			next = start + 1
		}
		start = next
	}
	return chunks, nil
}
