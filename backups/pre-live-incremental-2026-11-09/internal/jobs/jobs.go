package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"example.com/internal/config"
	"example.com/internal/diarization"
	"example.com/internal/inference"
	"example.com/internal/repository"
	"example.com/internal/services"
	dbservices "example.com/internal/services/db"
	logClient "github.com/EsanSamuel/sensory/LogClient"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	TypeMeetingProcess = "meeting:process"
)

type MeetingProcessPayload struct {
	MeetingID        uuid.UUID `json:"meeting_id"`
	AudioPath        string    `json:"audio_path"`
	WhisperModelPath string    `json:"whisper_model_path"`
}

type JobManager struct {
	client        *asynq.Client
	server        *asynq.Server
	mux           *asynq.ServeMux
	transcription services.TranscribeService
	meetings      *dbservices.MeetingService
	transcripts   *dbservices.TranscriptService
	logger        *logClient.Client
}

func NewJobManager(
	cfg *config.Config,
	transcription services.TranscribeService,
	meetings *dbservices.MeetingService,
	transcripts *dbservices.TranscriptService,
	logger *logClient.Client,
) *JobManager {
	redisAddr := fmt.Sprintf("%s:%s", cfg.Redis.Host, cfg.Redis.Port)
	redisOpt := asynq.RedisClientOpt{
		Addr:     redisAddr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	}

	client := asynq.NewClient(redisOpt)
	server := asynq.NewServer(
		redisOpt,
		asynq.Config{
			Concurrency: 2, // Limit concurrent heavy AI inference jobs
			Queues: map[string]int{
				"default": 1,
			},
			RetryDelayFunc: func(n int, e error, t *asynq.Task) time.Duration {
				return 10 * time.Second
			},
		},
	)

	jm := &JobManager{
		client:        client,
		server:        server,
		mux:           asynq.NewServeMux(),
		transcription: transcription,
		meetings:      meetings,
		transcripts:   transcripts,
		logger:        logger,
	}

	jm.mux.HandleFunc(TypeMeetingProcess, jm.handleMeetingProcess)
	return jm
}

func (jm *JobManager) EnqueueMeetingProcess(ctx context.Context, payload MeetingProcessPayload) (*asynq.TaskInfo, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshaling task payload: %w", err)
	}

	task := asynq.NewTask(TypeMeetingProcess, data, asynq.MaxRetry(1), asynq.Timeout(3*time.Hour))
	return jm.client.EnqueueContext(ctx, task)
}

func (jm *JobManager) Start() error {
	return jm.server.Start(jm.mux)
}

func (jm *JobManager) Shutdown() {
	jm.server.Shutdown()
	_ = jm.client.Close()
}

// transcribeAudioChunks transcribes chunk files with a small worker pool, restores
// source-relative timestamps, and assigns overlap words to exactly one chunk.
func transcribeAudioChunks(ctx context.Context, transcriber services.TranscribeService, chunks []services.AudioChunk, meetingID, modelPath string) (services.TranscriptionResult, error) {
	if len(chunks) == 0 {
		return services.TranscriptionResult{}, fmt.Errorf("no audio chunks were created")
	}
	workers := 2
	if raw := os.Getenv("WHISPER_CHUNK_WORKERS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			workers = n
		}
	}
	if workers > 4 {
		workers = 4
	}
	if workers > len(chunks) {
		workers = len(chunks)
	}
	outputs := make([]*services.WhisperOutput, len(chunks))
	errs := make([]error, len(chunks))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if err := ctx.Err(); err != nil {
					errs[i] = err
					continue
				}
				result, err := transcriber.TranscribeWAV(chunks[i].FilePath, fmt.Sprintf("%s_chunk_%04d", meetingID, chunks[i].Index), modelPath)
				if err == nil {
					outputs[i], err = transcriber.ConvertTranscribedJsonToStruct([]byte(result.Result))
				}
				if err != nil {
					errs[i] = fmt.Errorf("chunk %d: %w", chunks[i].Index, err)
					continue
				}
			}
		}()
	}
	for i := range chunks {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return services.TranscriptionResult{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return services.TranscriptionResult{}, err
	}
	merged := make([]services.WhisperEntry, 0)
	for i, output := range outputs {
		if output == nil {
			return services.TranscriptionResult{}, fmt.Errorf("chunk %d returned no transcription", chunks[i].Index)
		}
		offsetMS := chunks[i].StartTime.Milliseconds()
		left := int64(0)
		if i > 0 {
			left = (chunks[i-1].EndTime.Milliseconds() + chunks[i].StartTime.Milliseconds()) / 2
		}
		right := chunks[i].EndTime.Milliseconds()
		if i+1 < len(chunks) {
			right = (chunks[i].EndTime.Milliseconds() + chunks[i+1].StartTime.Milliseconds()) / 2
		}
		for _, entry := range output.Transcription {
			globalStart, globalEnd := entry.Offsets.From+offsetMS, entry.Offsets.To+offsetMS
			midpoint := globalStart + (globalEnd-globalStart)/2
			if midpoint < left || (i+1 < len(chunks) && midpoint >= right) {
				continue
			}
			entry.Offsets.From, entry.Offsets.To = globalStart, globalEnd
			merged = append(merged, entry)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Offsets.From < merged[j].Offsets.From })
	data, err := json.Marshal(services.WhisperOutput{Transcription: merged})
	if err != nil {
		return services.TranscriptionResult{}, err
	}
	// Multiple chunk processes ran, so a single PID would produce misleading CPU/RAM metrics.
	return services.TranscriptionResult{Result: string(data)}, nil
}

func (jm *JobManager) handleMeetingProcess(ctx context.Context, t *asynq.Task) error {
	var payload MeetingProcessPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshaling meeting process payload: %w", err)
	}

	meetingID := payload.MeetingID
	audioPath := payload.AudioPath
	whisperModelPath := payload.WhisperModelPath

	fail := func(step string, err error) error {
		errMsg := fmt.Sprintf("%s: %v", step, err)
		if jm.logger != nil {
			jm.logger.ERROR(fmt.Sprintf("Job failed for meeting %s: %s", meetingID, errMsg))
		}
		failCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = jm.meetings.UpdateMeetingProcessingStatus(failCtx, meetingID, "FAILED", 0, step, errMsg)
		return err
	}

	defer func() {
		if r := recover(); r != nil {
			failCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = jm.meetings.UpdateMeetingProcessingStatus(failCtx, meetingID, "FAILED", 0, "Panic in job worker", fmt.Sprintf("%v", r))
		} else if ctx.Err() != nil {
			failCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = jm.meetings.UpdateMeetingProcessingStatus(failCtx, meetingID, "FAILED", 0, "Job timed out or cancelled", ctx.Err().Error())
		}
	}()

	// 1. Initial Processing State
	_, _ = jm.meetings.UpdateMeetingProcessingStatus(ctx, meetingID, "PROCESSING", 10, "Transcribing audio with Whisper", "")

	// 2. Transcription with duration awareness
	meetingRecord, _ := jm.meetings.GetMeeting(ctx, meetingID)
	if meetingRecord.DurationSeconds > 0 && jm.logger != nil {
		jm.logger.INFO(fmt.Sprintf("Transcribing meeting %s with duration=%.1fs", meetingID, meetingRecord.DurationSeconds))
	}
	if meetingRecord.DurationSeconds > 900.0 && os.Getenv("WHISPER_AUTO_FAST_MODE") != "false" {
		if fb := os.Getenv("WHISPER_FALLBACK_MODEL_PATH"); fb != "" {
			whisperModelPath = fb
		}
	}
	startTime := time.Now()
	var whisperJSON services.TranscriptionResult
	var err error
	if meetingRecord.DurationSeconds > (5 * 60) {
		chunks, splitErr := services.SplitWAVFile(audioPath, meetingID.String(), filepath.Join("audio", "chunks", meetingID.String()), 5*time.Minute, 2*time.Second)
		if splitErr != nil {
			return fail("Splitting audio failed", splitErr)
		}
		for _, chunk := range chunks {
			defer os.Remove(chunk.FilePath)
			defer os.Remove(chunk.FilePath + ".json")
		}
		whisperJSON, err = transcribeAudioChunks(ctx, jm.transcription, chunks, meetingID.String(), whisperModelPath)
	} else {
		whisperJSON, err = jm.transcription.TranscribeWAV(audioPath, meetingID.String(), whisperModelPath)
	}
	if err != nil {
		return fail("Transcription failed", err)
	}

	transcriptElapsed := time.Since(startTime).Seconds()
	meetingRecord, err = jm.meetings.GetMeeting(ctx, meetingID)
	if err == nil {
		whisperInference, infErr := inference.CollectWhisperMetrics(whisperJSON.Pid, time.Duration(transcriptElapsed*float64(time.Second)), meetingRecord.DurationSeconds)
		if infErr == nil && jm.logger != nil {
			jm.logger.INFO(fmt.Sprintf(
				"WHISPER INFERENCE METRICS | meeting_id=%s | duration=%.2fs | cpu=%.2f%% | ram=%d | inference_time=%.2fs | RTF=%.2f",
				meetingID, whisperInference.AudioDuration, whisperInference.CPU, whisperInference.RAM, whisperInference.InferenceTime, whisperInference.RealTimeFactor,
			))
		}
	}

	transcriptionStruct, err := jm.transcription.ConvertTranscribedJsonToStruct([]byte(whisperJSON.Result))
	if err != nil {
		return fail("Converting transcription failed", err)
	}

	// 3. Diarization
	_, _ = jm.meetings.UpdateMeetingProcessingStatus(ctx, meetingID, "DIARIZING", 40, "Running speaker diarization", "")
	diarizationSegments, err := diarization.RunDiarization(audioPath)
	if err != nil {
		return fail("Diarization failed", err)
	}

	// 4. Merging Segments
	_, _ = jm.meetings.UpdateMeetingProcessingStatus(ctx, meetingID, "MERGING", 60, "Aligning transcript and speaker segments", "")
	mergedSegments, err := jm.transcription.MergeTranscriptionWithDiarization(transcriptionStruct, diarizationSegments, meetingID.String())
	if err != nil {
		return fail("Merging diarization with transcription failed", err)
	}

	for _, segment := range mergedSegments {
		if _, err := jm.transcripts.CreateTranscriptSegment(ctx, repository.TranscriptSegment{
			MeetingID: meetingID,
			StartTime: segment.Start,
			EndTime:   segment.End,
			SpeakerID: segment.Speaker,
			Speaker:   segment.Speaker,
			Text:      segment.Text,
		}); err != nil {
			return fail("Saving transcript segment failed", err)
		}
	}

	// Extract speaker audio and perform automatic speaker naming.
	automaticNaming := true

	fmt.Println("Extracting speaker audio...", automaticNaming)

	if err := jm.transcription.ExtractSpeakerAudio(meetingID, automaticNaming); err != nil {
		return fail("Extracting speaker audio failed", err)
	}

	// Load the updated transcript containing recognized speaker names.
	meetingFile := fmt.Sprintf("%s_transcript.json", meetingID)
	meetingFilePath := filepath.Join("transcripts", meetingFile)

	// Default to the original transcript.
	transcriptForSummary := mergedSegments

	data, err := os.ReadFile(meetingFilePath)
	if err != nil {
		fmt.Printf("Could not read updated transcript: %v. Using original transcript.\n", err)
	} else {
		var updatedTranscript []services.MergedSegment

		if err := json.Unmarshal(data, &updatedTranscript); err != nil {
			fmt.Printf("Could not unmarshal updated transcript: %v. Using original transcript.\n", err)
		} else if len(updatedTranscript) > 0 {
			transcriptForSummary = updatedTranscript
			fmt.Println("Using updated transcript with speaker names.")
		} else {
			fmt.Println("Updated transcript is empty. Using original transcript.")
		}
	}

	fmt.Printf("Loaded %d transcript segments for summarization\n", len(transcriptForSummary))

	// 5. Summarization & Action Items
	_, _ = jm.meetings.UpdateMeetingProcessingStatus(
		ctx,
		meetingID,
		"SUMMARIZING",
		80,
		"Generating summary, decisions, and action items",
		"",
	)

	chunks := jm.transcription.ChunkTranscript(
		transcriptForSummary,
		180.0,
		meetingID,
	)

	summarizationResult, err := jm.transcription.SummarizeTranscripts(chunks, meetingID.String(), meetingID)
	if err != nil {
		return fail("Summarizing transcript failed", err)
	}

	var summaries []string
	for _, analysis := range summarizationResult {
		if analysis.Summary != "" {
			summaries = append(summaries, analysis.Summary)
		}

		for _, decision := range analysis.Decisions {
			if _, err := jm.meetings.CreateMeetingDecision(ctx, repository.MeetingDecision{
				MeetingID:        meetingID,
				Decision:         decision.Text,
				TimestampSeconds: decision.Timestamp,
			}); err != nil {
				return fail("Saving meeting decision failed", err)
			}
		}

		for _, actionItem := range analysis.ActionItems {
			assignee := ""
			if actionItem.Assignee != nil {
				assignee = *actionItem.Assignee
			}
			if _, err := jm.meetings.CreateMeetingActionItem(ctx, repository.MeetingActionItem{
				MeetingID:        meetingID,
				Task:             actionItem.Task,
				Assignee:         assignee,
				TimestampSeconds: actionItem.Timestamp,
			}); err != nil {
				return fail("Saving meeting action item failed", err)
			}
		}
	}

	finalSummary, err := jm.transcription.SummaryAllSummaryChunks(summaries)
	if err == nil && finalSummary != "" {
		_ = jm.meetings.AddSummary(ctx, meetingID, finalSummary)
	}

	// 6. Complete
	_, _ = jm.meetings.UpdateMeetingProcessingStatus(ctx, meetingID, "COMPLETED", 100, "Finished", "")
	if jm.logger != nil {
		jm.logger.INFO(fmt.Sprintf("Successfully processed meeting %s", meetingID))
	}

	return nil
}
