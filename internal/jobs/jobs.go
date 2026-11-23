package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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
	"github.com/redis/go-redis/v9"
)

const (
	TypeMeetingProcess       = "meeting:process"
	TypeAudioChunkProcess    = "meeting:audio-chunk"
	TypeMeetingFinalizeAudio = "meeting:finalize-incremental-audio"
	queueLive                = "live"
	queueRecovery            = "default"
)

type MeetingProcessPayload struct {
	MeetingID        uuid.UUID `json:"meeting_id"`
	AudioPath        string    `json:"audio_path"`
	WhisperModelPath string    `json:"whisper_model_path"`
}

type AudioChunkProcessPayload struct {
	Chunk            services.AudioChunk `json:"chunk"`
	WhisperModelPath string              `json:"whisper_model_path"`
}

type MeetingFinalizeAudioPayload struct {
	MeetingID        uuid.UUID `json:"meeting_id"`
	AudioPath        string    `json:"audio_path"`
	WhisperModelPath string    `json:"whisper_model_path"`
}

type JobManager struct {
	client           *asynq.Client
	liveServer       *asynq.Server
	backgroundServer *asynq.Server
	mux              *asynq.ServeMux
	transcription    services.TranscribeService
	meetings         *dbservices.MeetingService
	transcripts      *dbservices.TranscriptService
	logger           *logClient.Client
	redisClient      *redis.Client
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
	redisClient := redis.NewClient(&redis.Options{
		Addr:     redisAddr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	liveServer := asynq.NewServer(
		redisOpt,
		asynq.Config{
			Concurrency: 1,
			Queues: map[string]int{
				queueLive: 1,
			},
			RetryDelayFunc: func(n int, e error, t *asynq.Task) time.Duration {
				return 10 * time.Second
			},
		},
	)
	backgroundServer := asynq.NewServer(
		redisOpt,
		asynq.Config{
			Concurrency: 1,
			Queues: map[string]int{
				queueRecovery: 1,
			},
			RetryDelayFunc: func(n int, e error, t *asynq.Task) time.Duration {
				return 10 * time.Second
			},
		},
	)

	jm := &JobManager{
		client:           client,
		liveServer:       liveServer,
		backgroundServer: backgroundServer,
		mux:              asynq.NewServeMux(),
		transcription:    transcription,
		meetings:         meetings,
		transcripts:      transcripts,
		logger:           logger,
		redisClient:      redisClient,
	}

	jm.mux.HandleFunc(TypeMeetingProcess, jm.handleMeetingProcess)
	jm.mux.HandleFunc(TypeAudioChunkProcess, jm.handleAudioChunkProcess)
	jm.mux.HandleFunc(TypeMeetingFinalizeAudio, jm.handleMeetingFinalizeAudio)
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := jm.redisClient.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("connecting to Redis for background transcription jobs: %w", err)
	}
	if err := jm.recoverIncrementalAudioTasks(); err != nil {
		return fmt.Errorf("recovering incremental audio tasks: %w", err)
	}
	if err := jm.liveServer.Start(jm.mux); err != nil {
		return fmt.Errorf("starting live transcription worker: %w", err)
	}
	if err := jm.backgroundServer.Start(jm.mux); err != nil {
		jm.liveServer.Shutdown()
		return fmt.Errorf("starting recovery/finalization worker: %w", err)
	}
	return nil
}

func (jm *JobManager) EnqueueAudioChunk(ctx context.Context, chunk services.AudioChunk, modelPath string) (*asynq.TaskInfo, error) {
	return jm.enqueueAudioChunk(ctx, chunk, modelPath, queueLive)
}

func (jm *JobManager) enqueueAudioChunk(ctx context.Context, chunk services.AudioChunk, modelPath, queue string) (*asynq.TaskInfo, error) {
	data, err := json.Marshal(AudioChunkProcessPayload{Chunk: chunk, WhisperModelPath: modelPath})
	if err != nil {
		return nil, fmt.Errorf("marshaling audio chunk task: %w", err)
	}
	task := asynq.NewTask(TypeAudioChunkProcess, data, asynq.MaxRetry(20), asynq.Timeout(30*time.Minute), asynq.Unique(72*time.Hour), asynq.Queue(queue))
	info, err := jm.client.EnqueueContext(ctx, task)
	if errors.Is(err, asynq.ErrDuplicateTask) {
		return nil, nil
	}
	return info, err
}

func (jm *JobManager) EnqueueMeetingFinalizeAudio(ctx context.Context, payload MeetingFinalizeAudioPayload) (*asynq.TaskInfo, error) {
	return jm.enqueueMeetingFinalizeAudio(ctx, payload, queueRecovery)
}

func (jm *JobManager) enqueueMeetingFinalizeAudio(ctx context.Context, payload MeetingFinalizeAudioPayload, queue string) (*asynq.TaskInfo, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshaling incremental finalizer task: %w", err)
	}
	task := asynq.NewTask(TypeMeetingFinalizeAudio, data, asynq.MaxRetry(20), asynq.Timeout(3*time.Hour), asynq.Unique(72*time.Hour), asynq.Queue(queue))
	return jm.client.EnqueueContext(ctx, task)
}

func (jm *JobManager) Shutdown() {
	jm.liveServer.Shutdown()
	jm.backgroundServer.Shutdown()
	_ = jm.client.Close()
	_ = jm.redisClient.Close()
}

func (jm *JobManager) recoverIncrementalAudioTasks() error {
	readyFiles, err := filepath.Glob(filepath.Join("audio", "live_chunks", "*", "*.wav.ready.json"))
	if err != nil {
		return err
	}
	for _, readyPath := range readyFiles {
		data, err := os.ReadFile(readyPath)
		if err != nil {
			return err
		}
		var chunk services.AudioChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return fmt.Errorf("reading %s: %w", readyPath, err)
		}
		if _, err := os.Stat(chunk.FilePath + ".done"); err == nil {
			continue
		}
		if _, err := jm.enqueueAudioChunk(context.Background(), chunk, os.Getenv("WHISPER_MODEL_PATH"), queueRecovery); err != nil {
			return err
		}
	}
	finalizeFiles, err := filepath.Glob(filepath.Join("audio", "live_chunks", "*", "finalize.json"))
	if err != nil {
		return err
	}
	for _, finalizePath := range finalizeFiles {
		data, err := os.ReadFile(finalizePath)
		if err != nil {
			return err
		}
		var payload MeetingFinalizeAudioPayload
		if err := json.Unmarshal(data, &payload); err != nil {
			return fmt.Errorf("reading %s: %w", finalizePath, err)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(finalizePath), "finalized")); err == nil {
			continue
		}
		if _, err := jm.enqueueMeetingFinalizeAudio(context.Background(), payload, queueRecovery); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
			return err
		}
	}
	return nil
}

func (jm *JobManager) handleAudioChunkProcess(ctx context.Context, task *asynq.Task) error {
	var payload AudioChunkProcessPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshaling audio chunk task: %w", err)
	}
	chunk := payload.Chunk
	meetingID, err := uuid.Parse(chunk.MeetingID)
	if err != nil {
		return fmt.Errorf("invalid meeting ID on chunk %d: %w", chunk.Index, err)
	}
	if _, err := os.Stat(chunk.FilePath + ".done"); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("checking completion marker for chunk %d: %w", chunk.Index, err)
	}
	fmt.Printf("[Audio Chunk] picked up meeting=%s index=%d file=%s\n", chunk.MeetingID, chunk.Index, chunk.FilePath)
	transcriptPath := chunk.FilePath + ".transcript.json"
	var output *services.WhisperOutput
	if data, err := os.ReadFile(transcriptPath); err == nil {
		output, err = jm.transcription.ConvertTranscribedJsonToStruct(data)
		if err != nil {
			return fmt.Errorf("reading saved transcription for chunk %d: %w", chunk.Index, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	} else {
		fmt.Printf("[Audio Chunk] starting transcription meeting=%s index=%d\n", chunk.MeetingID, chunk.Index)
		result, err := jm.transcription.TranscribeWAV(chunk.FilePath, fmt.Sprintf("%s_chunk_%04d", chunk.MeetingID, chunk.Index), payload.WhisperModelPath)
		if err != nil {
			fmt.Printf("[Audio Chunk] transcription failed meeting=%s index=%d: %v\n", chunk.MeetingID, chunk.Index, err)
			return fmt.Errorf("transcribing chunk %d: %w", chunk.Index, err)
		}
		output, err = jm.transcription.ConvertTranscribedJsonToStruct([]byte(result.Result))
		if err != nil {
			return fmt.Errorf("decoding transcription for chunk %d: %w", chunk.Index, err)
		}
		offsetMS := chunk.StartTime.Milliseconds()
		for i := range output.Transcription {
			output.Transcription[i].Offsets.From += offsetMS
			output.Transcription[i].Offsets.To += offsetMS
		}
		data, err := json.Marshal(output)
		if err != nil {
			return err
		}
		if err := writeAtomicFile(transcriptPath, data); err != nil {
			return err
		}
	}
	for i, entry := range output.Transcription {
		if _, err := jm.transcripts.CreateChunkTranscriptSegment(ctx, repository.TranscriptSegment{
			MeetingID: meetingID, StartTime: float64(entry.Offsets.From) / 1000,
			EndTime: float64(entry.Offsets.To) / 1000, SpeakerID: "SPEAKER_PENDING", Text: strings.TrimSpace(entry.Text),
			ChunkIndex: int32(chunk.Index), ChunkSegmentIndex: int32(i),
		}); err != nil {
			return fmt.Errorf("persisting chunk %d transcript segment %d: %w", chunk.Index, i, err)
		}
	}
	if err := writeAtomicFile(chunk.FilePath+".done", []byte(time.Now().UTC().Format(time.RFC3339Nano))); err != nil {
		return err
	}
	fmt.Printf("[Audio Chunk] completed meeting=%s index=%d segments=%d\n", chunk.MeetingID, chunk.Index, len(output.Transcription))
	return nil
}

func (jm *JobManager) handleMeetingFinalizeAudio(ctx context.Context, task *asynq.Task) error {
	var payload MeetingFinalizeAudioPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshaling incremental finalizer task: %w", err)
	}
	meetingID := payload.MeetingID
	fail := func(step string, err error) error {
		_, _ = jm.meetings.UpdateMeetingProcessingStatus(ctx, meetingID, "FAILED", 0, step, err.Error())
		return err
	}
	chunkDir := filepath.Join("audio", "live_chunks", meetingID.String())
	if meeting, err := jm.meetings.GetMeeting(ctx, meetingID); err == nil && meeting.ProcessingStatus == "COMPLETED" {
		return writeAtomicFile(filepath.Join(chunkDir, "finalized"), []byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	readyFiles, err := filepath.Glob(filepath.Join(chunkDir, "*.wav.ready.json"))
	if err != nil {
		return fail("Checking audio chunks failed", err)
	}
	if len(readyFiles) == 0 {
		return fail("No audio chunks found", fmt.Errorf("no finalized audio chunks for meeting %s", meetingID))
	}
	chunks := make([]services.AudioChunk, 0, len(readyFiles))
	for _, readyPath := range readyFiles {
		data, err := os.ReadFile(readyPath)
		if err != nil {
			return fail("Reading audio chunk metadata failed", err)
		}
		var chunk services.AudioChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return fail("Reading audio chunk metadata failed", err)
		}
		if _, err := os.Stat(chunk.FilePath + ".done"); err != nil {
			return fmt.Errorf("audio chunk %d is not processed yet", chunk.Index)
		}
		chunks = append(chunks, chunk)
	}
	if _, liveErr := os.Stat(filepath.Join(chunkDir, "live_failed")); liveErr == nil {
		// The full WAV is the recovery source if live decoding failed mid-call.
		result, err := jm.transcription.TranscribeWAV(payload.AudioPath, meetingID.String(), payload.WhisperModelPath)
		if err != nil {
			return fail("Fallback whole-recording transcription failed", err)
		}
		transcription, err := jm.transcription.ConvertTranscribedJsonToStruct([]byte(result.Result))
		if err != nil {
			return fail("Reading fallback transcription failed", err)
		}
		if err := jm.transcripts.DeleteTranscriptSegmentsByMeeting(ctx, meetingID); err != nil {
			return fail("Replacing partial chunk transcript failed", err)
		}
		if err := jm.completeTranscription(ctx, meetingID, payload.AudioPath, transcription, false, fail); err != nil {
			return err
		}
		return writeAtomicFile(filepath.Join(chunkDir, "finalized"), []byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	entries := make([]services.WhisperEntry, 0)
	for _, chunk := range chunks {
		data, err := os.ReadFile(chunk.FilePath + ".transcript.json")
		if err != nil {
			return fail("Reading chunk transcription failed", err)
		}
		var output services.WhisperOutput
		if err := json.Unmarshal(data, &output); err != nil {
			return fail("Reading chunk transcription failed", err)
		}
		for i, entry := range output.Transcription {
			entry.ChunkIndex, entry.ChunkSegmentIndex = int32(chunk.Index), int32(i)
			entries = append(entries, entry)
		}
	}

	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Offsets.From < entries[j].Offsets.From })
	if _, err := jm.meetings.UpdateMeetingProcessingStatus(ctx, meetingID, "PROCESSING", 30, "Finalizing speakers and summary", ""); err != nil {
		return fail("Updating meeting status failed", err)
	}
	if err := jm.completeTranscription(ctx, meetingID, payload.AudioPath, &services.WhisperOutput{Transcription: entries}, true, fail); err != nil {
		return err
	}
	return writeAtomicFile(filepath.Join(chunkDir, "finalized"), []byte(time.Now().UTC().Format(time.RFC3339Nano)))
}

func writeAtomicFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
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

	return jm.completeTranscription(ctx, meetingID, audioPath, transcriptionStruct, false, fail)
	return nil
}

func (jm *JobManager) completeTranscription(ctx context.Context, meetingID uuid.UUID, audioPath string, transcriptionStruct *services.WhisperOutput, incremental bool, fail func(string, error) error) error {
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

	if incremental {
		rows, err := jm.transcripts.ListTranscriptSegments(ctx, meetingID)
		if err != nil {
			return fail("Loading incremental transcript failed", err)
		}
		byChunkPosition := make(map[[2]int32]repository.TranscriptSegment, len(rows))
		for _, row := range rows {
			if row.ChunkIndex >= 0 && row.ChunkSegmentIndex >= 0 {
				byChunkPosition[[2]int32{row.ChunkIndex, row.ChunkSegmentIndex}] = row
			}
		}
		for _, segment := range mergedSegments {
			key := [2]int32{segment.ChunkIndex, segment.ChunkSegmentIndex}
			row, ok := byChunkPosition[key]
			if !ok {
				return fail("Aligning finalized transcript failed", fmt.Errorf("missing persisted chunk segment %v", key))
			}
			row.StartTime, row.EndTime, row.SpeakerID, row.Speaker, row.Text = segment.Start, segment.End, segment.SpeakerID, segment.Speaker, segment.Text
			if _, err := jm.transcripts.UpdateTranscriptSegment(ctx, row); err != nil {
				return fail("Updating finalized transcript failed", err)
			}
		}
	} else {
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
	if incremental {
		if err := jm.meetings.DeleteMeetingDecisions(ctx, meetingID); err != nil {
			return fail("Resetting generated decisions failed", err)
		}
		if err := jm.meetings.DeleteMeetingActionItems(ctx, meetingID); err != nil {
			return fail("Resetting generated action items failed", err)
		}
	}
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
