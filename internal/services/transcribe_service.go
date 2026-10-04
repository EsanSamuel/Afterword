package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"example.com/internal/diarization"
	"example.com/internal/llm"
	"example.com/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
)

type TranscriptionResult struct {
	Result string
	Pid    int
}

type WhisperOutput struct {
	SystemInfo    string         `json:"systeminfo"`
	Model         WhisperModel   `json:"model"`
	Params        WhisperParams  `json:"params"`
	Result        WhisperResult  `json:"result"`
	Transcription []WhisperEntry `json:"transcription"`
}

type WhisperModel struct {
	Type         string    `json:"type"`
	Multilingual bool      `json:"multilingual"`
	Vocab        int       `json:"vocab"`
	Audio        AudioText `json:"audio"`
	Text         AudioText `json:"text"`
	Mels         int       `json:"mels"`
	Ftype        int       `json:"ftype"`
}

type AudioText struct {
	Ctx   int `json:"ctx"`
	State int `json:"state"`
	Head  int `json:"head"`
	Layer int `json:"layer"`
}

type WhisperParams struct {
	Model     string `json:"model"`
	Language  string `json:"language"`
	Translate bool   `json:"translate"`
}

type WhisperResult struct {
	Language string `json:"language"`
}

type WhisperEntry struct {
	Timestamps Timestamps `json:"timestamps"`
	Offsets    Offsets    `json:"offsets"`
	Text       string     `json:"text"`
}

type Timestamps struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type Offsets struct {
	From int64 `json:"from"` // milliseconds
	To   int64 `json:"to"`
}

type DiarizationSegment struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker string  `json:"speaker"`
}

type MergedSegment struct {
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	SpeakerID string  `json:"speaker_id"`
	Speaker   string  `json:"speaker"`
	Text      string  `json:"text"`
}

type UpdateTranscriptSegmentSpeaker struct {
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	SpeakerID string  `json:"speaker_id"`
	Speaker   string  `json:"speaker"`
	Text      string  `json:"text"`
}

type TranscriptChunk struct {
	Segments []MergedSegment
	Start    float64
	End      float64
}

type SummarizationResult struct {
	Summary string
	Index   int
	Err     error
}

type MeetingAnalysis struct {
	Summary     string       `json:"summary"`
	Decisions   []Decision   `json:"decisions"`
	ActionItems []ActionItem `json:"action_items"`
}

type Decision struct {
	Text      string  `json:"text"`
	Timestamp float64 `json:"timestamp"`
}

type ActionItem struct {
	Task      string  `json:"task"`
	Assignee  *string `json:"assignee"`
	Timestamp float64 `json:"timestamp"`
}

type TranscribeService interface {
	ConvertTranscribedJsonToStruct(jsonData []byte) (*WhisperOutput, error)
	TranscribeWAV(audioPath, audioID, modelPath string) (TranscriptionResult, error)
	MergeTranscriptionWithDiarization(transcription *WhisperOutput, diarizationSegments []diarization.Segment, audioID string) ([]MergedSegment, error)
	ChunkTranscript(transcripts []MergedSegment, maxDuration float64, meetingID uuid.UUID) []TranscriptChunk
	SummarizeTranscripts(transcriptChunks []TranscriptChunk, audioID string, meetingID uuid.UUID) ([]MeetingAnalysis, error)
	IndexChunksAsync(ctx context.Context, chunks []TranscriptChunk, meetingID uuid.UUID)
	UpdateSpeakers(ctx context.Context, meetingID uuid.UUID, speakers map[string]string) error
	SummaryAllSummaryChunks(summaries []string) (string, error)
	ChatWithTranscript(ctx context.Context, meetingID uuid.UUID, query string) (string, error)
	GenerateTranscriptFromLocalFile(ctx context.Context, meetingID uuid.UUID) ([]MergedSegment, error)
}

type transcribeService struct {
	llm            llm.LLMService
	vector         repository.VectorRepository
	transcriptRepo repository.TranscriptRepository
}

func NewTranscribeService(llmSvc llm.LLMService, vector repository.VectorRepository, transcriptRepo repository.TranscriptRepository) TranscribeService {
	return &transcribeService{
		llm:            llmSvc,
		vector:         vector,
		transcriptRepo: transcriptRepo,
	}
}

func (s *transcribeService) ConvertTranscribedJsonToStruct(jsonData []byte) (*WhisperOutput, error) {
	var output WhisperOutput
	err := json.Unmarshal(jsonData, &output)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal transcription data: %v", err)
	}
	return &output, nil
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

func resolvePython() string {
	candidates := []string{"python3", "py", "python"}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return "python3"
}

func (s *transcribeService) TranscribeWAV(audioPath, audioID, modelPath string) (TranscriptionResult, error) {
	// 1. Resolve Whisper CLI path
	cliPath := os.Getenv("WHISPER_CLI_PATH")
	if cliPath == "" {
		candidates := []string{
			filepath.Join("whisper", "whisper.cpp", "build", "bin", "whisper-cli"),
			filepath.Join("whisper", "whisper.cpp", "build", "bin", "Release", "whisper-cli.exe"),
			filepath.Join("whisper", "whisper.cpp", "build", "bin", "whisper-cli.exe"),
		}
		for _, c := range candidates {
			if fileExists(c) {
				cliPath = c
				break
			}
		}
		if cliPath == "" {
			if p, err := exec.LookPath("whisper-cli"); err == nil {
				cliPath = p
			}
		}
	}

	// 2. Resolve Model Path
	resolvedModelPath := modelPath
	if resolvedModelPath == "" || !fileExists(resolvedModelPath) {
		if envModel := os.Getenv("WHISPER_MODEL_PATH"); envModel != "" && fileExists(envModel) {
			resolvedModelPath = envModel
		} else {
			modelCandidates := []string{
				filepath.Join("whisper", "whisper.cpp", "models", "ggml-base.bin"),
				filepath.Join("whisper", "whisper.cpp", "ggml-base.bin"),
				filepath.Join("whisper", "whisper.cpp", "models", "ggml-tiny.en.bin"),
				filepath.Join("whisper", "whisper.cpp", "ggml-tiny.en.bin"),
			}
			for _, m := range modelCandidates {
				if fileExists(m) {
					resolvedModelPath = m
					break
				}
			}
		}
	}

	// 3. If whisper-cli and model file are found, run whisper-cli
	if cliPath != "" && fileExists(resolvedModelPath) {
		cmd := exec.Command(cliPath, "-m", resolvedModelPath, "-f", audioPath, "-oj")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr

		if err := cmd.Run(); err != nil {
			return TranscriptionResult{}, fmt.Errorf("whisper-cli failed: %v: %s", err, stderr.String())
		}

		pid := 0
		if cmd.Process != nil {
			pid = cmd.Process.Pid
		}

		outputFilePath := audioPath + ".json"
		data, err := os.ReadFile(outputFilePath)
		if err != nil {
			return TranscriptionResult{}, fmt.Errorf("reading whisper output at %s (stderr: %s): %w", outputFilePath, stderr.String(), err)
		}
		return TranscriptionResult{Result: string(data), Pid: pid}, nil
	}

	// 4. Fallback to python/transcribe.py if whisper-cli is not available
	pythonPath := resolvePython()
	scriptPath := filepath.Join("python", "transcribe.py")
	if fileExists(scriptPath) && pythonPath != "" {
		modelName := os.Getenv("WHISPER_MODEL")
		if modelName == "" {
			modelName = "base"
		}
		cmd := exec.Command(pythonPath, scriptPath, audioPath, modelName)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return TranscriptionResult{}, fmt.Errorf("python transcribe failed: %v (stderr: %s)", err, stderr.String())
		}
		pid := 0
		if cmd.Process != nil {
			pid = cmd.Process.Pid
		}
		return TranscriptionResult{Result: string(out), Pid: pid}, nil
	}

	return TranscriptionResult{}, fmt.Errorf("neither whisper-cli nor python transcriber found; build whisper.cpp or install faster-whisper")
}

func overlap(start1, end1, start2, end2 float64) float64 {
	o := math.Min(end1, end2) - math.Max(start1, start2)
	if o < 0 {
		return 0
	}
	return o
}

func (s *transcribeService) MergeTranscriptionWithDiarization(transcription *WhisperOutput, diarizationSegments []diarization.Segment, audioID string) ([]MergedSegment, error) {
	merged := make([]MergedSegment, 0, len(transcription.Transcription))

	for _, w := range transcription.Transcription {
		bestSpeaker := "SPEAKER_00"
		bestOverlap := 0.0

		for _, d := range diarizationSegments {
			// Whisper offsets are milliseconds; diarization segments are seconds.
			o := overlap(float64(w.Offsets.From)/1000, float64(w.Offsets.To)/1000, d.Start, d.End)
			if o > bestOverlap {
				bestOverlap = o
				bestSpeaker = d.Speaker
			}
		}
		merged = append(merged, MergedSegment{
			Start:   float64(w.Offsets.From) / 1000,
			End:     float64(w.Offsets.To) / 1000,
			Speaker: bestSpeaker,
			Text:    w.Text,
		})
	}

	// Save the merged segments to a JSON file for later reference
	transcriptFolder := "transcripts"
	if _, err := os.Stat(transcriptFolder); os.IsNotExist(err) {
		if err := os.Mkdir(transcriptFolder, 0755); err != nil {
			return nil, fmt.Errorf("failed to create transcript folder: %v", err)
		}
	}

	serilaizedMerged, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to serialize merged segments: %v", err)
	}

	transcriptPath := filepath.Join(transcriptFolder, fmt.Sprintf("%s_transcript.json", audioID))
	err = os.WriteFile(transcriptPath, serilaizedMerged, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to create transcript file: %v", err)
	}

	return merged, nil
}

func (s *transcribeService) ChunkTranscript(segments []MergedSegment, maxDuration float64, meetingID uuid.UUID) []TranscriptChunk {
	var chunks []TranscriptChunk

	if len(segments) == 0 {
		return chunks
	}

	// create the first chunk
	current := TranscriptChunk{
		Start: segments[0].Start,
	}

	// iterate through the segments and create chunks based on the maxDuration
	for _, segment := range segments {
		duration := segment.End - current.Start

		// if the current chunk has segments and the duration exceeds maxDuration, finalize the current chunk and start a new one
		if len(current.Segments) > 0 && duration > maxDuration {
			current.End = current.Segments[len(current.Segments)-1].End
			chunks = append(chunks, current)

			// start a new chunk with the current segment
			current = TranscriptChunk{
				Start: segment.Start,
			}
		}
		// add the segment to the current chunk
		current.Segments = append(current.Segments, segment)
	}

	// finalize the last chunk if it has segments
	if len(current.Segments) > 0 {
		current.End = current.Segments[len(current.Segments)-1].End
		chunks = append(chunks, current)
	}

	// Asynchronously index chunks into vector database so that embedding generation
	// never blocks, delays, or fails the meeting summarization pipeline.
	go s.IndexChunksAsync(context.Background(), chunks, meetingID)

	return chunks
}

func (s *transcribeService) IndexChunksAsync(ctx context.Context, chunks []TranscriptChunk, meetingID uuid.UUID) {
	if s.vector == nil || s.llm == nil {
		return
	}
	for _, chunk := range chunks {
		chunkString := FormatChunk(chunk)
		embedding, err := s.llm.GenerateEmbedding(ctx, chunkString)
		if err != nil {
			fmt.Printf("Warning: error generating embedding for chunk: %v\n", err)
			continue
		}

		_, err = s.vector.CreateVector(ctx, repository.CreateTranscriptVectorEmbeddingParams{
			MeetingID: pgtype.UUID{Bytes: meetingID, Valid: true},
			Chunk:     chunkString,
			Embedding: pgvector.NewVector(embedding),
		})
		if err != nil {
			fmt.Printf("Warning: error saving vector to db: %v\n", err)
			continue
		}
	}
}

func FormatChunk(chunk TranscriptChunk) string {
	var b strings.Builder

	for _, segment := range chunk.Segments {
		fmt.Fprintf(
			&b,
			"[%.2f - %.2f] %s: %s\n",
			segment.Start,
			segment.End,
			segment.Speaker,
			segment.Text,
		)
	}

	return b.String()
}

func cleanJSONResponse(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```json") {
		s = strings.TrimPrefix(s, "```json")
	} else if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```")
	}
	if strings.HasSuffix(s, "```") {
		s = strings.TrimSuffix(s, "```")
	}
	s = strings.TrimSpace(s)
	first := strings.Index(s, "{")
	last := strings.LastIndex(s, "}")
	if first != -1 && last != -1 && last > first {
		s = s[first : last+1]
	}
	return strings.TrimSpace(s)
}

func (s *transcribeService) SummarizeTranscripts(transcriptChunks []TranscriptChunk, audioID string, meetingID uuid.UUID) ([]MeetingAnalysis, error) {
	if len(transcriptChunks) == 0 {
		return []MeetingAnalysis{}, fmt.Errorf("no transcript chunks provided for summarization")
	}

	summarizedTranscripts := make([]string, len(transcriptChunks))
	results := make(chan SummarizationResult, len(transcriptChunks))

	for i, chunk := range transcriptChunks {
		formattedChunks := FormatChunk(chunk)
		prompt := fmt.Sprintf(`You are a meeting analysis assistant.

Analyze the following meeting transcript and extract the important information.

Your response MUST be valid JSON and MUST follow this exact structure:

{
  "summary": "A concise summary of the discussion.",
  "decisions": [
    {
      "text": "A decision that was explicitly made during the meeting.",
      "timestamp": 42.5
    }
  ],
  "action_items": [
    {
      "task": "The task that needs to be completed.",
      "assignee": "The speaker responsible for completing the task.",
      "timestamp": 67.2
    }
  ]
}

Rules:

1. Return ONLY valid JSON.
2. Do not use Markdown.
3. Do not include Markdown code fences around the response.
4. The "summary" must briefly describe the important points discussed.
5. Only include decisions that were actually made. Do not invent decisions.
6. Only include action items that were actually assigned or clearly agreed upon.
7. If the assignee is not clear, use null.
8. If there are no decisions, return an empty array.
9. If there are no action items, return an empty array.
10. Preserve the speaker identifiers exactly as they appear in the transcript.
11. Do not invent information that is not present in the transcript.
12. For every decision, use the timestamp of the transcript segment where the decision was made.
13. For every action item, use the timestamp of the transcript segment where the task was assigned or agreed upon.
14. Timestamps must be returned in seconds as a number.
15. Do not create timestamps that are not present in the transcript.

Transcript: %v`, formattedChunks)

		// Semaphore to limit concurrent LLM requests to 2 to protect Ollama
		sem := make(chan struct{}, 2)
		go func(index int, prompt string) {
			sem <- struct{}{}
			defer func() { <-sem }()

			summarizedTranscript, err := s.llm.Generate(context.Background(), prompt)
			if err != nil {
				fmt.Printf("Warning: error summarizing transcript chunk %d: %v\n", index, err)
				results <- SummarizationResult{Index: index, Err: err}
				return
			}
			results <- SummarizationResult{Index: index, Summary: cleanJSONResponse(summarizedTranscript)}
		}(i, prompt)
	}

	// Collect exactly one result for every chunk.
	for range transcriptChunks {
		result := <-results

		if result.Err != nil {
			fmt.Printf("Warning: failed to summarize chunk %d: %v. Using fallback.\n", result.Index, result.Err)
			summarizedTranscripts[result.Index] = `{"summary":"","decisions":[],"action_items":[]}`
			continue
		}

		summarizedTranscripts[result.Index] = result.Summary
	}

	var analyses []MeetingAnalysis

	for i, summary := range summarizedTranscripts {
		var summaryStruct MeetingAnalysis
		err := json.Unmarshal([]byte(summary), &summaryStruct)
		if err != nil {
			fmt.Printf("Warning: failed to unmarshal chunk %d analysis: %v. Using fallback.\n", i, err)
			analyses = append(analyses, MeetingAnalysis{
				Summary:     "Discussion section.",
				Decisions:   []Decision{},
				ActionItems: []ActionItem{},
			})
			continue
		}
		analyses = append(analyses, summaryStruct)
	}

	if err := os.MkdirAll("summaries", 0755); err != nil {
		return nil, fmt.Errorf("failed to create summaries directory: %w", err)
	}

	filename := fmt.Sprintf("%s_meeting_analysis.json", audioID)
	summaryPath := filepath.Join("summaries", filename)
	summaryData, err := json.MarshalIndent(analyses, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to marshal meeting analysis: %w", err)
	}

	if err := os.WriteFile(summaryPath, summaryData, 0644); err != nil {
		return nil, fmt.Errorf("failed to write meeting analysis file: %w", err)
	}

	return analyses, nil
}

func (s *transcribeService) SummaryAllSummaryChunks(summaries []string) (string, error) {
	combinedSummaries := strings.Join(summaries, "\n\n---\n\n")
	prompt := fmt.Sprintf(`
You are an expert meeting-summary synthesizer.

You will receive multiple summaries generated from different chunks of the same meeting. Your task is to combine them into ONE detailed, coherent, and accurate final meeting summary.

IMPORTANT:
- The summaries are chronological chunks of the same meeting.
- The output must read like a single unified meeting summary, NOT a collection of separate notes.
- Do not repeat topics simply because they appeared in multiple chunks. Consolidate them logically.
- Do not invent information that is not present in the provided summaries.

FORMAT YOUR RESPONSE EXACTLY AS FOLLOWS:

# Meeting Summary

## 1. Overview
A high-level summary (2-4 sentences) stating the primary purpose of the meeting and the main topics discussed.

## 2. Key Discussion Points
Describe the major topics discussed during the meeting in logical order.

## 3. Decisions Made
List all final decisions confirmed during the meeting in bullet points. If no decisions were made, state "None recorded."

## 4. Action Items
List every concrete task assigned or agreed upon. Use the following format for each item:
- **[Assignee]** Task description

## 5. Open Questions / Next Steps
List any unresolved issues or planned follow-ups mentioned.

## 6. Final Outcome / Conclusion
A brief concluding statement summarizing where things stand at the end of the meeting.

RULES:
- Maintain a professional, neutral tone.
- Do not mention that you are combining summaries.
- Output clean text without wrapping in markdown code blocks.

The following are summaries of consecutive chunks from the same meeting:

%s

OUTPUT:
Return only the final meeting summary using the sections described above.
`, combinedSummaries)

	summary, err := s.llm.Generate(context.Background(), prompt)
	if err != nil {
		return "", fmt.Errorf("failed to summary all summary chunks into one: %w", err)
	}
	return cleanJSONResponse(summary), nil
}

func (s *transcribeService) UpdateSpeakers(ctx context.Context, meetingID uuid.UUID, speakers map[string]string) error {
	for speakerID, speakerName := range speakers {
		err := s.transcriptRepo.UpdateTranscriptSpeaker(ctx, repository.UpdateSpeakerParams{
			MeetingID: pgtype.UUID{Bytes: meetingID, Valid: true},
			SpeakerID: speakerID,
			Speaker:   pgtype.Text{String: speakerName, Valid: speakerName != ""},
		})
		if err != nil {
			return fmt.Errorf("failed to update meeting speakers name: %w", err)
		}
	}

	// Update local transcript cache file if it exists
	meetingFile := fmt.Sprintf("%s_transcript.json", meetingID)
	meetingFilePath := filepath.Join("transcripts", meetingFile)

	data, err := os.ReadFile(meetingFilePath)
	if err == nil {
		var transcriptFile []UpdateTranscriptSegmentSpeaker
		if err := json.Unmarshal(data, &transcriptFile); err == nil {
			for i := range transcriptFile {
				speakerID := transcriptFile[i].Speaker
				if name, ok := speakers[transcriptFile[i].Speaker]; ok {
					transcriptFile[i].SpeakerID = speakerID
					transcriptFile[i].Speaker = name
				}
			}
			if indent, err := json.MarshalIndent(transcriptFile, "", "  "); err == nil {
				_ = os.WriteFile(meetingFilePath, indent, 0644)
			}
		}
	}

	return nil
}

func (s *transcribeService) ChatWithTranscript(ctx context.Context, meetingID uuid.UUID, query string) (string, error) {
	queryEmbedding, err := s.llm.GenerateEmbedding(ctx, query)
	if err != nil {
		return "", fmt.Errorf("failed to embed query: %v", err)
	}

	results, err := s.vector.SearchTranscriptChunk(ctx, repository.SearchTranscriptChunkParams{
		MeetingID: pgtype.UUID{Bytes: meetingID, Valid: true},
		Embedding: pgvector.NewVector(queryEmbedding),
		Limit:     5,
	})
	if err != nil {
		return "", fmt.Errorf("failed to search transcript chunks: %v", err)
	}

	if len(results) == 0 {
		return "", fmt.Errorf("no relevant transcript context found")
	}

	var contextBuilder strings.Builder
	for _, r := range results {
		contextBuilder.WriteString(r.Chunk)
		contextBuilder.WriteString("\n---\n")
	}

	prompt := fmt.Sprintf(
		"You are answering questions about a meeting transcript. Use only the context below to answer.\n\nContext:\n%s\n\nQuestion: %s\nAnswer:",
		contextBuilder.String(),
		query,
	)

	answer, err := s.llm.Generate(ctx, prompt)
	if err != nil {
		return "", fmt.Errorf("failed to generate answer: %v", err)
	}

	return answer, nil
}

func (s *transcribeService) GenerateTranscriptFromLocalFile(ctx context.Context, meetingID uuid.UUID) ([]MergedSegment, error) {
	meetingFile := fmt.Sprintf("%s_transcript.json", meetingID)
	meetingFilePath := filepath.Join("transcripts", meetingFile)

	data, err := os.ReadFile(meetingFilePath)
	if err != nil {
		// Fallback to querying database if file does not exist
		segments, dbErr := s.transcriptRepo.ListTranscriptSegments(ctx, meetingID)
		if dbErr != nil || len(segments) == 0 {
			return nil, fmt.Errorf("failed to read transcript file and no DB segments found: %v", err)
		}
		merged := make([]MergedSegment, len(segments))
		for i, seg := range segments {
			merged[i] = MergedSegment{
				Start:     seg.StartTime,
				End:       seg.EndTime,
				SpeakerID: seg.SpeakerID,
				Speaker:   seg.Speaker,
				Text:      seg.Text,
			}
		}
		return merged, nil
	}

	var transcriptFile []MergedSegment
	if err := json.Unmarshal(data, &transcriptFile); err != nil {
		return nil, fmt.Errorf("failed to unmarshal transcript file: %w", err)
	}

	return transcriptFile, nil
}
