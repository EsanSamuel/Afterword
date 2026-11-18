package services

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"example.com/internal/config"
	"example.com/internal/diarization"
	"example.com/internal/embeddings"
	"example.com/internal/llm"
	"example.com/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	Timestamps        Timestamps `json:"timestamps"`
	Offsets           Offsets    `json:"offsets"`
	Text              string     `json:"text"`
	ChunkIndex        int32      `json:"-"`
	ChunkSegmentIndex int32      `json:"-"`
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
	Start             float64 `json:"start"`
	End               float64 `json:"end"`
	SpeakerID         string  `json:"speaker_id"`
	Speaker           string  `json:"speaker"`
	Text              string  `json:"text"`
	ChunkIndex        int32   `json:"-"`
	ChunkSegmentIndex int32   `json:"-"`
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

type speakerAudioSegment struct {
	Start float64
	End   float64
	Name  string
}

type UpdateSpeakersRequest struct {
	Speakers map[string]string `json:"speakers"`
}

type TranscribeService interface {
	ConvertTranscribedJsonToStruct(jsonData []byte) (*WhisperOutput, error)
	TranscribeWAV(audioPath, audioID, modelPath string) (TranscriptionResult, error)
	MergeTranscriptionWithDiarization(transcription *WhisperOutput, diarizationSegments []diarization.Segment, audioID string) ([]MergedSegment, error)
	ChunkTranscript(transcripts []MergedSegment, maxDuration float64, meetingID uuid.UUID) []TranscriptChunk
	SummarizeTranscripts(transcriptChunks []TranscriptChunk, audioID string, meetingID uuid.UUID) ([]MeetingAnalysis, error)
	IndexChunksAsync(ctx context.Context, chunks []TranscriptChunk, meetingID uuid.UUID)
	UpdateSpeakerNamesOnly(ctx context.Context, meetingID uuid.UUID, speakers map[string]string) error
	UpdateSpeakers(ctx context.Context, meetingID uuid.UUID, speakers map[string]string) error
	GenerateVoiceEmbedding(ctx context.Context, voiceAudioPath string, diarizationLabel string, speakerName string, meetingID uuid.UUID, automaticNaming bool) error
	ExtractSpeakerAudio(meetingID uuid.UUID, automaticNaming bool) error
	IngestParticipants(ctx context.Context, meetingID uuid.UUID, name string) error
	SummaryAllSummaryChunks(summaries []string) (string, error)
	ChatWithTranscript(ctx context.Context, meetingID uuid.UUID, query string) (string, error)
	GenerateTranscriptFromLocalFile(ctx context.Context, meetingID uuid.UUID) ([]MergedSegment, error)
	RetryTranscriptPersistence(ctx context.Context, meetingID uuid.UUID) error
	persistTranscriptSegments(ctx context.Context, meetingID uuid.UUID, transcript []MergedSegment) error
}

type transcribeService struct {
	llm            llm.LLMService
	vector         repository.VectorRepository
	transcriptRepo repository.TranscriptRepository
	meetingRepo    repository.MeetingRepository
	speakerRepo    repository.SpeakerRepository
	cfg            config.TranscriptionConfig
}

func NewTranscribeService(llmSvc llm.LLMService, vector repository.VectorRepository, transcriptRepo repository.TranscriptRepository, meetingRepo repository.MeetingRepository, speakerRepo repository.SpeakerRepository, cfg config.TranscriptionConfig) TranscribeService {
	return &transcribeService{
		llm:            llmSvc,
		vector:         vector,
		transcriptRepo: transcriptRepo,
		meetingRepo:    meetingRepo,
		speakerRepo:    speakerRepo,
		cfg:            cfg,
	}
}

func probeAudioDuration(path string) float64 {
	cmd := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", path)
	out, err := cmd.Output()
	if err == nil {
		if dur, parseErr := strconv.ParseFloat(strings.TrimSpace(string(out)), 64); parseErr == nil && dur > 0 {
			return dur
		}
	}

	if f, err := os.Open(path); err == nil {
		defer f.Close()
		var riffHdr [12]byte
		if n, err := io.ReadFull(f, riffHdr[:]); err == nil && n == 12 && string(riffHdr[0:4]) == "RIFF" && string(riffHdr[8:12]) == "WAVE" {
			var byteRate uint32
			for {
				var chunkHdr [8]byte
				if _, err := io.ReadFull(f, chunkHdr[:]); err != nil {
					break
				}
				chunkID := string(chunkHdr[0:4])
				chunkSize := binary.LittleEndian.Uint32(chunkHdr[4:8])

				if chunkID == "fmt " {
					fmtBuf := make([]byte, chunkSize)
					if _, err := io.ReadFull(f, fmtBuf); err == nil && len(fmtBuf) >= 12 {
						byteRate = binary.LittleEndian.Uint32(fmtBuf[8:12])
					}
				} else if chunkID == "data" {
					if byteRate > 0 && chunkSize > 0 {
						return float64(chunkSize) / float64(byteRate)
					}
					break
				} else {
					if _, err := f.Seek(int64(chunkSize), io.SeekCurrent); err != nil {
						break
					}
				}
			}
		}
	}
	return 0.0
}

func (s *transcribeService) resolveModelPaths(requestedModelPath string, duration float64) (primary string, fallback string, routingReason string) {
	primaryCandidates := []string{
		requestedModelPath,
		s.cfg.WhisperModelPath,
		os.Getenv("WHISPER_MODEL_PATH"),
		"/app/models/ggml-large-v3-turbo-q5_0.bin",
		filepath.Join("whisper", "whisper.cpp", "models", "ggml-large-v3-turbo-q5_0.bin"),
		filepath.Join("whisper", "whisper.cpp", "models", "ggml-large-v3-turbo.bin"),
		"/app/models/ggml-base.bin",
		filepath.Join("whisper", "whisper.cpp", "models", "ggml-base.bin"),
		filepath.Join("whisper", "whisper.cpp", "ggml-base.bin"),
	}

	for _, cand := range primaryCandidates {
		if cand != "" {
			if fileExists(cand) {
				primary = cand
				break
			}
			relCand := filepath.Join("..", "..", cand)
			if fileExists(relCand) {
				primary = relCand
				break
			}
		}
	}
	if primary == "" {
		if requestedModelPath != "" {
			primary = requestedModelPath
		} else if s.cfg.WhisperModelPath != "" {
			primary = s.cfg.WhisperModelPath
		} else {
			primary = "/app/models/ggml-large-v3-turbo-q5_0.bin"
		}
	}

	fallbackCandidates := []string{
		s.cfg.FallbackModelPath,
		os.Getenv("WHISPER_FALLBACK_MODEL_PATH"),
		"/app/models/ggml-base.bin",
		filepath.Join("whisper", "whisper.cpp", "models", "ggml-base.bin"),
		filepath.Join("whisper", "whisper.cpp", "ggml-base.bin"),
		filepath.Join("whisper", "whisper.cpp", "models", "ggml-tiny.en.bin"),
	}

	for _, cand := range fallbackCandidates {
		if cand != "" {
			if fileExists(cand) {
				fallback = cand
				break
			}
			relCand := filepath.Join("..", "..", cand)
			if fileExists(relCand) {
				fallback = relCand
				break
			}
		}
	}
	if fallback == "" {
		if s.cfg.FallbackModelPath != "" {
			fallback = s.cfg.FallbackModelPath
		} else {
			fallback = "/app/models/ggml-base.bin"
		}
	}

	autoFast := s.cfg.AutoFastMode
	if envFast := os.Getenv("WHISPER_AUTO_FAST_MODE"); envFast != "" {
		if b, err := strconv.ParseBool(envFast); err == nil {
			autoFast = b
		}
	}

	threshold := s.cfg.FastModeThresholdSeconds
	if threshold <= 0 {
		threshold = 900.0 // 15 minutes default
	}
	if envThreshold := os.Getenv("WHISPER_FAST_MODE_THRESHOLD_SECONDS"); envThreshold != "" {
		if f, err := strconv.ParseFloat(envThreshold, 64); err == nil && f > 0 {
			threshold = f
		}
	}

	// Adaptive Workload Cascading:
	// If audio duration exceeds threshold, automatically route directly to fast fallback model
	if autoFast && duration > threshold && fallback != "" && fallback != primary {
		routingReason = fmt.Sprintf("audio duration (%.1fs) exceeds threshold (%.1fs); auto-routing to fast model (%s) for rapid turnaround", duration, threshold, filepath.Base(fallback))
		primary = fallback
	}

	return primary, fallback, routingReason
}

func runWhisperCli(cliPath, modelPath, audioPath, lang, threads string) (TranscriptionResult, error) {
	cliArgs := []string{"-m", modelPath, "-f", audioPath, "-oj"}
	if lang != "" {
		cliArgs = append(cliArgs, "-l", lang)
	}
	if threads != "" {
		cliArgs = append(cliArgs, "-t", threads)
	}
	// Greedy decoding (-bs 1 -bo 1) is 40% faster on CPU
	cliArgs = append(cliArgs, "-bs", "1", "-bo", "1")

	cmd := exec.Command(cliPath, cliArgs...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return TranscriptionResult{}, fmt.Errorf("whisper-cli failed with model %s: %v: %s", filepath.Base(modelPath), err, stderr.String())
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
	cliPath := s.cfg.WhisperCLIPath
	if cliPath == "" {
		cliPath = os.Getenv("WHISPER_CLI_PATH")
	}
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

	// 2. Resolve Model Paths and Adaptive Route based on audio duration
	audioDuration := probeAudioDuration(audioPath)
	primaryModel, fallbackModel, routingReason := s.resolveModelPaths(modelPath, audioDuration)
	fmt.Printf("[Whisper] resolved cli=%q cli_exists=%t model=%q model_exists=%t audio=%q duration=%.1fs\n",
		cliPath, fileExists(cliPath), primaryModel, fileExists(primaryModel), audioPath, audioDuration)
	if routingReason != "" {
		fmt.Printf("[Whisper Adaptive] %s\n", routingReason)
	}

	lang := s.cfg.Language
	if lang == "" {
		lang = os.Getenv("TRANSCRIPTION_LANGUAGE")
	}
	if lang == "" {
		lang = "en"
	}

	threads := s.cfg.Threads
	if threads == "" {
		threads = os.Getenv("WHISPER_THREADS")
	}
	if threads == "" {
		threads = "8"
	}

	// 3. Execute with Whisper CLI & Automated Model Fallback
	if cliPath != "" && fileExists(primaryModel) {
		res, err := runWhisperCli(cliPath, primaryModel, audioPath, lang, threads)
		if err == nil {
			return res, nil
		}

		// Automated Model Fallback: If primary execution failed, retry with fallback model
		if fallbackModel != "" && fallbackModel != primaryModel && fileExists(fallbackModel) {
			fmt.Printf("[Whisper Fallback] Primary model (%s) failed: %v. Retrying with fallback model (%s)...\n", filepath.Base(primaryModel), err, filepath.Base(fallbackModel))
			resFallback, fallbackErr := runWhisperCli(cliPath, fallbackModel, audioPath, lang, threads)
			if fallbackErr == nil {
				fmt.Printf("[Whisper Fallback] Fallback model (%s) succeeded!\n", filepath.Base(fallbackModel))
				return resFallback, nil
			}
			return TranscriptionResult{}, fmt.Errorf("primary model failed (%v) and fallback model failed (%v)", err, fallbackErr)
		}
		return TranscriptionResult{}, err
	}

	// 4. Fallback to python/transcribe.py if whisper-cli is not available
	pythonPath := resolvePython()
	scriptPath := filepath.Join("python", "transcribe.py")
	if fileExists(scriptPath) && pythonPath != "" {
		modelName := s.cfg.Model
		if modelName == "" {
			modelName = os.Getenv("WHISPER_MODEL")
		}
		if modelName == "" {
			modelName = "base"
		}
		fmt.Printf("[Whisper] whisper-cli unavailable or model missing; starting Python fallback executable=%q script=%q model=%q audio=%q\n",
			pythonPath, scriptPath, modelName, audioPath)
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
			Start:             float64(w.Offsets.From) / 1000,
			End:               float64(w.Offsets.To) / 1000,
			SpeakerID:         bestSpeaker,
			Speaker:           bestSpeaker,
			Text:              w.Text,
			ChunkIndex:        w.ChunkIndex,
			ChunkSegmentIndex: w.ChunkSegmentIndex,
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

func extractiveFallbackAnalysis(chunk TranscriptChunk) MeetingAnalysis {
	var fullText strings.Builder
	for _, seg := range chunk.Segments {
		fullText.WriteString(seg.Speaker + ": " + seg.Text + "\n")
	}

	text := fullText.String()
	lines := strings.Split(text, "\n")
	var summarySentences []string
	var decisions []Decision
	var actionItems []ActionItem

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)

		// Heuristic Decision extraction
		if strings.Contains(lower, "agreed") || strings.Contains(lower, "decided") || strings.Contains(lower, "concluded") || strings.Contains(lower, "approved") || strings.Contains(lower, "confirmed") {
			decisions = append(decisions, Decision{
				Text:      trimmed,
				Timestamp: chunk.Start,
			})
		}

		// Heuristic Action Item extraction
		if strings.Contains(lower, "will ") || strings.Contains(lower, "action") || strings.Contains(lower, "need to") || strings.Contains(lower, "task") || strings.Contains(lower, "assigned") || strings.Contains(lower, "follow up") || strings.Contains(lower, "deadline") {
			actionItems = append(actionItems, ActionItem{
				Task:      trimmed,
				Assignee:  nil,
				Timestamp: chunk.Start,
			})
		}

		if len(summarySentences) < 3 && len(trimmed) > 15 {
			summarySentences = append(summarySentences, trimmed)
		}
	}

	summary := strings.Join(summarySentences, " ")
	if summary == "" {
		summary = fmt.Sprintf("Discussion between %.1fs and %.1fs covering meeting topics.", chunk.Start, chunk.End)
	}

	return MeetingAnalysis{
		Summary:     summary,
		Decisions:   decisions,
		ActionItems: actionItems,
	}
}

func (s *transcribeService) SummarizeTranscripts(transcriptChunks []TranscriptChunk, audioID string, meetingID uuid.UUID) ([]MeetingAnalysis, error) {
	if len(transcriptChunks) == 0 {
		return []MeetingAnalysis{}, fmt.Errorf("no transcript chunks provided for summarization")
	}

	summarizedTranscripts := make([]string, len(transcriptChunks))
	results := make(chan SummarizationResult, len(transcriptChunks))

	// Shared semaphore across all chunks to serialize LLM queries and protect Ollama
	sem := make(chan struct{}, 1)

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
16. If they is a speaker name eg. "John Doe" in a transcript segment then use it instead of speaker identifiers

Transcript: %v`, formattedChunks)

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
			fmt.Printf("Warning: failed to summarize chunk %d: %v. Using extractive heuristic fallback.\n", result.Index, result.Err)
			fbAnalysis := extractiveFallbackAnalysis(transcriptChunks[result.Index])
			fbBytes, _ := json.Marshal(fbAnalysis)
			summarizedTranscripts[result.Index] = string(fbBytes)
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

FORMAT THE SUMMARY FOR QUICK READING:

## Overview
Write 2-3 plain-language sentences describing the purpose of the meeting and its main outcome.

## Key discussion points
Group related topics into concise bullets. Start each bullet with a short bold label, then explain the point in one or two sentences.

## Decisions
List only decisions that participants clearly agreed on. Omit this section when no decision was made.

## Action items
List concrete follow-up tasks as bullets in the format **Owner:** task. Use **Unassigned:** when a task is clear but no owner was named. Omit this section when there are no concrete tasks.

## Open questions & next steps
List unresolved questions and explicitly planned follow-ups. Omit this section when none were discussed.

RULES:
- Maintain a professional, neutral tone.
- Use the section headings exactly as written above, without numbering or all-caps headings.
- Do not add a "Meeting Summary" title; the interface already labels this content as a summary.
- Prefer familiar, specific words. Explain acronyms on first use when the transcript provides their meaning.
- Keep each bullet focused on one topic and remove repetition across chunks.
- Do not mention that you are combining summaries.
- Do not invent decisions, owners, dates, or outcomes. Do not add filler sections to say information is missing.
- Output clean text without wrapping in markdown code blocks.

The following are summaries of consecutive chunks from the same meeting:

%s

OUTPUT:
Return only the final meeting summary using the sections described above.
`, combinedSummaries)

	summary, err := s.llm.Generate(context.Background(), prompt)
	if err == nil && summary != "" {
		return cleanJSONResponse(summary), nil
	}

	// Automated Heuristic Synthesis Fallback
	fmt.Printf("[Heuristic Fallback] LLM synthesis failed (%v); synthesizing final summary from %d chunk summaries.\n", err, len(summaries))
	var sb strings.Builder
	sb.WriteString("## Overview\n")
	if len(summaries) > 0 {
		firstSummary := strings.Split(summaries[0], "\n")[0]
		sb.WriteString(firstSummary + "\n\n")
	} else {
		sb.WriteString("No meeting summary was available.\n\n")
	}

	if len(summaries) > 1 {
		sb.WriteString("## Key discussion points\n")
		for _, sum := range summaries[1:] {
			clean := strings.TrimSpace(strings.ReplaceAll(sum, "\n", " "))
			if len(clean) > 200 {
				clean = clean[:200] + "..."
			}
			if clean != "" {
				sb.WriteString(fmt.Sprintf("- %s\n", clean))
			}
		}
	}

	return sb.String(), nil
}

func (s *transcribeService) UpdateSpeakerNamesOnly(
	ctx context.Context,
	meetingID uuid.UUID,
	speakers map[string]string,
) error {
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
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read transcript cache: %w", err)
	}
	var transcriptFile []UpdateTranscriptSegmentSpeaker
	if err := json.Unmarshal(data, &transcriptFile); err != nil {
		return fmt.Errorf("decode transcript cache: %w", err)
	}
	for i := range transcriptFile {
		if name, ok := speakers[transcriptFile[i].SpeakerID]; ok {
			transcriptFile[i].Speaker = name
		}
	}
	updatedData, err := json.MarshalIndent(transcriptFile, "", "  ")
	if err != nil {
		return fmt.Errorf("encode transcript cache: %w", err)
	}
	if err := os.WriteFile(meetingFilePath, updatedData, 0644); err != nil {
		return fmt.Errorf("write transcript cache: %w", err)
	}

	return nil
}

func (s *transcribeService) UpdateSpeakers(
	ctx context.Context,
	meetingID uuid.UUID,
	speakers map[string]string,
) error {
	if err := s.UpdateSpeakerNamesOnly(
		ctx,
		meetingID,
		speakers,
	); err != nil {
		return err
	}

	if err := s.persistUserSpeakerProfileNames(ctx, meetingID, speakers); err != nil {
		return err
	}

	return s.ExtractSpeakerAudio(meetingID, false)
}

func (s *transcribeService) persistUserSpeakerProfileNames(
	ctx context.Context,
	meetingID uuid.UUID,
	speakers map[string]string,
) error {
	meeting, err := s.meetingRepo.GetMeeting(ctx, meetingID)
	if err != nil {
		return fmt.Errorf("get meeting: %w", err)
	}

	for label, name := range speakers {
		displayName := optionalSpeakerName(name)
		if displayName == nil {
			continue
		}

		meetingSpeaker, err := s.speakerRepo.GetMeetingSpeaker(ctx, meetingID, label)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("get meeting speaker %s: %w", label, err)
		}
		if meetingSpeaker.SpeakerProfileID == nil {
			continue
		}

		if err := s.applyDisplayNameToProfile(
			ctx,
			*meetingSpeaker.SpeakerProfileID,
			meeting.OrganizationId,
			meetingID,
			*displayName,
		); err != nil {
			return err
		}
	}

	return nil
}

func (s *transcribeService) applyDisplayNameToProfile(
	ctx context.Context,
	profileID uuid.UUID,
	organizationID uuid.UUID,
	meetingID uuid.UUID,
	displayName string,
) error {
	if _, err := s.speakerRepo.UpdateSpeakerProfileName(
		ctx,
		repository.UpdateSpeakerProfileNameParams{
			ID:             profileID,
			OrganizationID: organizationID,
			DisplayName:    &displayName,
		},
	); err != nil {
		return fmt.Errorf("update speaker profile name: %w", err)
	}

	return s.IngestParticipants(ctx, meetingID, displayName)
}

func safeFilePart(s string) string {
	var b strings.Builder

	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}

	return b.String()
}

func (s *transcribeService) ExtractSpeakerAudio(meetingID uuid.UUID, automaticNaming bool) error {
	return s.extractSpeakerAudio(context.Background(), meetingID, automaticNaming)
}

func (s *transcribeService) extractSpeakerAudio(ctx context.Context, meetingID uuid.UUID, automaticNaming bool) error {
	meetingFile := fmt.Sprintf(
		"%s_transcript.json",
		meetingID,
	)
	meetingFilePath := filepath.Join(
		"transcripts",
		meetingFile,
	)

	fmt.Printf("[speaker-audio] meeting=%s automaticNaming=%v\n",
		meetingID, automaticNaming)

	fmt.Printf("[speaker-audio] transcript path=%s\n",
		meetingFilePath)

	meeting, err := s.meetingRepo.GetMeeting(ctx, meetingID)
	if err != nil {
		return fmt.Errorf("get meeting: %w", err)
	}

	fmt.Println("meeting.AudioFile: ", meeting.AudioPath)
	audioFilePath := meeting.AudioPath

	// Read the transcript.
	savedData, err := os.ReadFile(meetingFilePath)
	if err != nil {
		return fmt.Errorf("read saved transcript: %w", err)
	}
	fmt.Printf("[speaker-audio] transcript segments=%d\n",
		len(savedData))

	var transcript []UpdateTranscriptSegmentSpeaker
	if err := json.Unmarshal(savedData, &transcript); err != nil {
		return fmt.Errorf("decode saved transcript: %w", err)
	}

	audioAbsPath, err := filepath.Abs(audioFilePath)
	if err != nil {
		return fmt.Errorf("resolve audio path: %w", err)
	}

	if _, err := os.Stat(audioAbsPath); err != nil {
		return fmt.Errorf("find source audio: %w", err)
	}

	outputDir := "speaker_segments"
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return err
	}

	// Group transcript segments by diarization speaker ID.
	// Each ID gets its own output WAV file.
	speakers := make(map[string][]speakerAudioSegment)

	for _, segment := range transcript {
		speakerID := strings.TrimSpace(segment.SpeakerID)
		start := segment.Start
		end := segment.End
		name := segment.Speaker

		fmt.Printf("[speaker-audio] speaker groups=%d\n",
			len(speakers))

		for speakerID, segments := range speakers {
			fmt.Printf(
				"[speaker-audio] label=%s segments=%d\n",
				speakerID,
				len(segments),
			)
		}

		if speakerID == "" || start < 0 || end <= start {
			continue
		}

		speakers[speakerID] = append(
			speakers[speakerID],
			speakerAudioSegment{
				Start: start,
				End:   end,
				Name:  name,
			},
		)
	}

	// Create a temporary directory for extracted clips.
	tempDir, err := os.MkdirTemp(
		outputDir,
		"extract-"+safeFilePart(meetingID.String())+"-",
	)

	if err != nil {
		return fmt.Errorf("create temporary directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	// Process speakers in a predictable order.
	speakerIDs := make([]string, 0, len(speakers))
	for speakerID := range speakers {
		speakerIDs = append(speakerIDs, speakerID)
	}
	sort.Strings(speakerIDs)

	for _, speakerID := range speakerIDs {
		segments := speakers[speakerID]

		// Ensure segments are concatenated chronologically.
		sort.Slice(segments, func(i, j int) bool {
			return segments[i].Start < segments[j].Start
		})

		var concatLines []string
		extractedCount := 0

		for i, segment := range segments {
			duration := segment.End - segment.Start
			if duration <= 0 {
				continue
			}

			chunkName := fmt.Sprintf(
				"segment_%04d.wav",
				i,
			)

			// Extract this speaker's segment from the original recording.
			cmd := exec.CommandContext(ctx,
				"ffmpeg",
				"-y",
				"-v", "error",
				"-i", audioAbsPath,
				"-ss", strconv.FormatFloat(
					segment.Start, 'f', 3, 64,
				),
				"-t", strconv.FormatFloat(
					duration, 'f', 3, 64,
				),
				"-ar", "16000",
				"-ac", "1",
				"-c:a", "pcm_s16le",
				chunkName,
			)
			cmd.Dir = tempDir

			if output, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf(
					"extract %s segment %d: %w: %s",
					speakerID, i, err, strings.TrimSpace(string(output)),
				)
			}

			// Paths are simple temporary filenames, so the concat
			// manifest does not need to contain absolute paths.
			concatLines = append(
				concatLines,
				fmt.Sprintf("file '%s'", chunkName),
			)
			extractedCount++
		}

		if extractedCount == 0 {
			continue
		}

		concatPath := filepath.Join(tempDir, "concat.txt")
		if err := os.WriteFile(
			concatPath,
			[]byte(strings.Join(concatLines, "\n")+"\n"),
			0644,
		); err != nil {
			return fmt.Errorf("write concat manifest: %w", err)
		}

		outputFile := filepath.Join(
			outputDir,
			fmt.Sprintf(
				"%s_%s.wav",
				safeFilePart(meetingID.String()),
				safeFilePart(speakers[speakerID][0].Name),
			),
		)

		// Concatenate the WAV files properly using FFmpeg.
		cmd := exec.CommandContext(ctx,
			"ffmpeg",
			"-y",
			"-v", "error",
			"-f", "concat",
			"-safe", "0",
			"-i", concatPath,
			"-c:a", "pcm_s16le",
			"-ar", "16000",
			"-ac", "1",
			outputFile,
		)

		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf(
				"concatenate %s audio: %w: %s",
				speakerID, err, strings.TrimSpace(string(output)),
			)
		}

		fmt.Printf(
			"Created speaker audio: %s (%d segments)\n",
			outputFile,
			extractedCount,
		)
		diarizationLabel := speakerID
		speakerName := speakers[speakerID][0].Name

		err := s.GenerateVoiceEmbedding(
			ctx,
			outputFile,
			diarizationLabel,
			speakerName,
			meetingID,
			automaticNaming,
		)
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *transcribeService) GenerateVoiceEmbedding(
	ctx context.Context,
	voiceAudioPath string,
	diarizationLabel string,
	speakerName string,
	meetingID uuid.UUID,
	automaticNaming bool,
) error {

	meeting, err := s.meetingRepo.GetMeeting(ctx, meetingID)
	if err != nil {
		return fmt.Errorf("get meeting: %w", err)
	}
	organizationID := meeting.OrganizationId

	existingSpeaker, err := s.speakerRepo.GetMeetingSpeaker(ctx, meetingID, diarizationLabel)
	if err == nil {
		if existingSpeaker.SpeakerProfileID == nil {
			return nil
		}
		if displayName := optionalSpeakerName(speakerName); displayName != nil && !automaticNaming {
			if err := s.applyDisplayNameToProfile(
				ctx,
				*existingSpeaker.SpeakerProfileID,
				organizationID,
				meetingID,
				*displayName,
			); err != nil {
				return err
			}
		}
		if automaticNaming {
			profile, err := s.speakerRepo.GetSpeakerProfile(ctx, *existingSpeaker.SpeakerProfileID, organizationID)
			if err != nil {
				return fmt.Errorf("get existing speaker profile: %w", err)
			}
			if profile.DisplayName != nil && isValidDisplayName(*profile.DisplayName) {
				if err := s.UpdateSpeakerNamesOnly(ctx, meetingID, map[string]string{
					diarizationLabel: *profile.DisplayName,
				}); err != nil {
					return fmt.Errorf("update transcript speaker name: %w", err)
				}
				if err := s.IngestParticipants(ctx, meetingID, *profile.DisplayName); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("get existing meeting speaker: %w", err)
	}

	fmt.Printf(
		"[voice-embedding] START meeting=%s label=%s name=%s automaticNaming=%v\n",
		meetingID,
		diarizationLabel,
		speakerName,
		automaticNaming,
	)
	outputDir := "speaker_embeddings"

	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("create embedding directory: %w", err)
	}

	// Generate the voice embedding.
	embedding, err := embeddings.RunVoiceEmbedding(voiceAudioPath, outputDir)
	if err != nil {
		return fmt.Errorf("generate voice embedding: %w", err)
	}

	if len(embedding.Embedding) != 192 {
		return fmt.Errorf(
			"invalid voice embedding dimensions: expected 192, got %d",
			len(embedding.Embedding),
		)
	}

	// Retrieve the meeting and its organization.
	// Search for similar speakers within the organization.
	matches, err := s.speakerRepo.FindClosestSpeakerEmbeddings(
		ctx,
		repository.FindClosestSpeakerEmbeddingsParams{
			OrganizationID: organizationID,
			ModelName:      embedding.Model,
			Embedding:      embedding.Embedding,
			Limit:          20,
		},
	)
	if err != nil {
		return fmt.Errorf("find matching speakers: %w", err)
	}

	meetingSpeakers, err := s.speakerRepo.ListMeetingSpeakers(ctx, meetingID, organizationID)
	if err != nil {
		return fmt.Errorf("list meeting speakers: %w", err)
	}
	usedProfiles := meetingSpeakerProfileIDs(meetingSpeakers)

	var profileID uuid.UUID
	matchStatus := "unmatched"

	// Reuse a profile only when a match passes the similarity
	// threshold and is not already assigned in this meeting.
	const maxCosineDistance = 0.25

	if len(matches) > 0 {
		fmt.Printf("Match distance: %f\n", matches[0].CosineDistance)
	}

	if matchedProfileID, ok := firstUnusedSpeakerMatch(matches, usedProfiles, maxCosineDistance); ok {
		profileID = matchedProfileID
		matchStatus = "suggested"

		profile, err := s.speakerRepo.GetSpeakerProfile(ctx, profileID, organizationID)
		if err != nil {
			return fmt.Errorf("get matched speaker profile: %w", err)
		}

		nameToUse := ""
		if profile.DisplayName != nil && isValidDisplayName(*profile.DisplayName) {
			nameToUse = strings.TrimSpace(*profile.DisplayName)
		} else if displayName := optionalSpeakerName(speakerName); displayName != nil {
			if _, err := s.speakerRepo.UpdateSpeakerProfileName(
				ctx,
				repository.UpdateSpeakerProfileNameParams{
					ID:             profileID,
					OrganizationID: organizationID,
					DisplayName:    displayName,
				},
			); err != nil {
				return fmt.Errorf("set speaker profile name: %w", err)
			}
			nameToUse = *displayName
		}

		if nameToUse != "" {
			if err := s.IngestParticipants(ctx, meetingID, nameToUse); err != nil {
				return err
			}
		}
	} else {
		displayName := optionalSpeakerName(speakerName)
		profile, err := s.speakerRepo.CreateSpeakerProfile(
			ctx,
			repository.CreateSpeakerProfileParams{
				OrganizationID: organizationID,
				DisplayName:    displayName,
			},
		)
		if err != nil {
			return fmt.Errorf("create speaker profile: %w", err)
		}
		if displayName != nil {
			if err := s.IngestParticipants(ctx, meetingID, *displayName); err != nil {
				return err
			}
		}

		profileID = profile.ID
	}

	// Save the new embedding against the selected profile.
	_, err = s.speakerRepo.InsertSpeakerEmbedding(
		ctx,
		repository.InsertSpeakerEmbeddingParams{
			OrganizationID:   organizationID,
			SpeakerProfileID: profileID,
			MeetingID:        &meetingID,
			ModelName:        embedding.Model,
			ModelVersion:     "1",
			Embedding:        embedding.Embedding,
		},
	)
	if err != nil {
		return fmt.Errorf("save speaker embedding: %w", err)
	}

	// Associate this diarization label with the profile
	// for the current meeting.
	_, err = s.speakerRepo.UpsertMeetingSpeaker(
		ctx,
		repository.UpsertMeetingSpeakerParams{
			MeetingID:        meetingID,
			OrganizationID:   organizationID,
			DiarizationLabel: diarizationLabel,
			SpeakerProfileID: &profileID,
			MatchStatus:      matchStatus,
		},
	)
	if err != nil {
		return fmt.Errorf("save meeting speaker mapping: %w", err)
	}

	if automaticNaming {
		fmt.Println("Automatic Naming Activated...")
		// Get the persistent speaker profile to obtain its display name.
		profile, err := s.speakerRepo.GetSpeakerProfile(
			ctx,
			profileID,
			organizationID,
		)
		if err != nil {
			return fmt.Errorf("get speaker profile: %w", err)
		}

		// Only rename the transcript when a real display name is available.
		if profile.DisplayName != nil && isValidDisplayName(*profile.DisplayName) {
			req := UpdateSpeakersRequest{
				Speakers: map[string]string{
					diarizationLabel: strings.TrimSpace(*profile.DisplayName),
				},
			}

			if err := s.UpdateSpeakerNamesOnly(ctx, meetingID, req.Speakers); err != nil {
				return fmt.Errorf("update transcript speaker names: %w", err)
			}
		}

		// Create Participants for the meeting.
		if profile.DisplayName != nil && isValidDisplayName(*profile.DisplayName) {
			if err := s.IngestParticipants(ctx, meetingID, *profile.DisplayName); err != nil {
				return err
			}
		}
		fmt.Println("Naming Automatically successfull!")
	}

	return nil
}

func (s *transcribeService) IngestParticipants(
	ctx context.Context,
	meetingID uuid.UUID,
	name string,
) error {
	participants, err := s.meetingRepo.ListMeetingParticipants(ctx, meetingID)
	if err != nil {
		return fmt.Errorf("list meeting participants: %w", err)
	}

	for _, participant := range participants {
		if participant.Name == name {
			fmt.Printf("Participant already exists: %s\n", name)
			return nil
		}
	}

	_, err = s.meetingRepo.CreateMeetingParticipant(
		ctx,
		repository.MeetingParticipant{
			MeetingID: meetingID,
			Name:      name,
			Role:      "participant",
			JoinedAt:  time.Now(),
		},
	)
	if err != nil {
		return fmt.Errorf("create meeting participant: %w", err)
	}

	return nil
}

func isValidDisplayName(name string) bool {
	name = strings.TrimSpace(name)

	if name == "" {
		return false
	}

	// Diarization labels are not real display names.
	if strings.HasPrefix(strings.ToUpper(name), "SPEAKER_") {
		return false
	}

	return true
}

func optionalSpeakerName(name string) *string {
	name = strings.TrimSpace(name)
	if !isValidDisplayName(name) {
		return nil
	}

	return &name
}

func meetingSpeakerProfileIDs(speakers []repository.MeetingSpeaker) map[uuid.UUID]struct{} {
	used := make(map[uuid.UUID]struct{}, len(speakers))
	for _, speaker := range speakers {
		if speaker.SpeakerProfileID != nil {
			used[*speaker.SpeakerProfileID] = struct{}{}
		}
	}
	return used
}

func firstUnusedSpeakerMatch(
	matches []repository.SpeakerEmbeddingMatch,
	usedProfileIDs map[uuid.UUID]struct{},
	maxCosineDistance float64,
) (uuid.UUID, bool) {
	for _, match := range matches {
		if match.CosineDistance > maxCosineDistance {
			break
		}
		if match.SpeakerProfileID == uuid.Nil {
			continue
		}
		if _, used := usedProfileIDs[match.SpeakerProfileID]; used {
			continue
		}
		return match.SpeakerProfileID, true
	}

	return uuid.Nil, false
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

func (s *transcribeService) RetryTranscriptPersistence(ctx context.Context, meetingID uuid.UUID) error {
	transcriptPath := fmt.Sprintf("%s_transcript.json", meetingID)
	transcriptFilePath := filepath.Join("transcripts", transcriptPath)

	data, err := os.ReadFile(transcriptFilePath)
	if err != nil {
		return fmt.Errorf("reading transcript file for meeting %s: %w", meetingID, err)
	}
	var transcript []MergedSegment
	if err := json.Unmarshal(data, &transcript); err != nil {
		return fmt.Errorf("unmarshaling transcript file for meeting %s: %w", meetingID, err)
	}
	if len(transcript) == 0 {
		return fmt.Errorf("transcript file for meeting %s contains no segments", meetingID)
	}

	if err := s.persistTranscriptSegments(ctx, meetingID, transcript); err != nil {
		return err
	}

	if err := s.extractSpeakerAudio(ctx, meetingID, true); err != nil {
		return fmt.Errorf("extracting speaker audio and applying automatic names: %w", err)
	}

	return nil
}

func (s *transcribeService) persistTranscriptSegments(ctx context.Context, meetingID uuid.UUID, transcript []MergedSegment) error {
	type segmentKey struct {
		start, end float64
		speakerID  string
	}
	existingSegments, err := s.transcriptRepo.ListTranscriptSegments(ctx, meetingID)
	if err != nil {
		return fmt.Errorf("listing persisted transcript segments for meeting %s: %w", meetingID, err)
	}
	existing := make(map[segmentKey]int, len(existingSegments))
	for _, segment := range existingSegments {
		key := segmentKey{start: segment.StartTime, end: segment.EndTime, speakerID: segment.SpeakerID}
		existing[key]++
	}

	for _, segment := range transcript {
		key := segmentKey{start: segment.Start, end: segment.End, speakerID: segment.SpeakerID}
		if existing[key] > 0 {
			existing[key]--
			continue
		}
		if _, err := s.transcriptRepo.CreateTranscriptSegment(ctx, repository.TranscriptSegment{
			MeetingID: meetingID,
			StartTime: segment.Start,
			EndTime:   segment.End,
			SpeakerID: segment.SpeakerID,
			Speaker:   segment.Speaker,
			Text:      segment.Text,
		}); err != nil {
			return fmt.Errorf("saving transcript segment for meeting %s at %.3f seconds: %w", meetingID, segment.Start, err)
		}
	}
	return nil
}
