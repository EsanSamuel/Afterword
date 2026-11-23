package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"example.com/internal/jobs"
	"example.com/internal/repository"
	"example.com/internal/services"
	dbservices "example.com/internal/services/db"
	logClient "github.com/EsanSamuel/sensory/LogClient"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type RecordingHandler struct {
	files         services.FileService
	audio         services.AudioService
	transcription services.TranscribeService
	meetings      *dbservices.MeetingService
	transcripts   *dbservices.TranscriptService
	jobManager    *jobs.JobManager
	meetBot       *services.GoogleMeetBotService
	teamsBot      *services.TeamsBotService
	zoomBot       *services.ZoomBotService
	Logger        *logClient.Client
}

type WhisperInferenceResult struct {
	CPU            float64 `json:"cpu"`
	RAM            uint64  `json:"ram"`
	InferenceTime  float64 `json:"inference_time"`
	RealTimeFactor float64 `json:"real_time_factor"`
	AudioDuration  float64 `json:"audio_duration"`
}

func NewRecordingHandler(
	files services.FileService,
	audio services.AudioService,
	transcription services.TranscribeService,
	meetings *dbservices.MeetingService,
	transcripts *dbservices.TranscriptService,
	jobManager *jobs.JobManager,
	meetBot *services.GoogleMeetBotService,
	teamsBot *services.TeamsBotService,
	zoomBot *services.ZoomBotService,
	Logger *logClient.Client,
) *RecordingHandler {
	return &RecordingHandler{
		files:         files,
		audio:         audio,
		transcription: transcription,
		meetings:      meetings,
		transcripts:   transcripts,
		jobManager:    jobManager,
		meetBot:       meetBot,
		teamsBot:      teamsBot,
		zoomBot:       zoomBot,
		Logger:        Logger,
	}
}

func (handler *RecordingHandler) Create(c *gin.Context) {
	file, err := c.FormFile("recording")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "recording file is required"})
		return
	}

	recording, err := handler.files.ReceiveRecording(c.Request.Context(), file)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	defer os.Remove(recording.Path)

	audio, err := handler.audio.ExtractAudio(c.Request.Context(), recording.Path)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}

	meetingID, err := uuid.Parse(audio.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("invalid audio meeting ID: %v", err)})
		return
	}
	startedAt := time.Now()

	OrganizationID, err := getOrganizationID(c)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	meeting, err := handler.meetings.CreateMeetingWithStatus(c.Request.Context(), repository.Meeting{
		ID:                 meetingID,
		Title:              recording.Filename,
		StartedAt:          startedAt,
		EndedAt:            startedAt.Add(audio.Duration),
		DurationSeconds:    audio.Duration.Seconds(),
		AudioPath:          audio.Path,
		OrganizationId:     OrganizationID,
		ProcessingStatus:   "PROCESSING",
		ProcessingProgress: 10,
		CurrentStep:        "Preparing transcript chunks",
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating meeting: %v", err)})
		return
	}

	whisperModelPath := os.Getenv("WHISPER_MODEL_PATH")
	autoFast := true
	if envFast := os.Getenv("WHISPER_AUTO_FAST_MODE"); envFast != "" {
		if b, err := strconv.ParseBool(envFast); err == nil {
			autoFast = b
		}
	}
	threshold := 900.0
	if envThresh := os.Getenv("WHISPER_FAST_MODE_THRESHOLD_SECONDS"); envThresh != "" {
		if f, err := strconv.ParseFloat(envThresh, 64); err == nil && f > 0 {
			threshold = f
		}
	}
	fallbackModel := os.Getenv("WHISPER_FALLBACK_MODEL_PATH")
	if fallbackModel == "" {
		fallbackModel = "/app/models/ggml-base.bin"
	}
	if autoFast && audio.Duration.Seconds() > threshold {
		whisperModelPath = fallbackModel
	}

	chunkDir := filepath.Join("audio", "live_chunks", meeting.ID.String())
	chunks, err := services.SplitWAVFile(audio.Path, meeting.ID.String(), chunkDir, time.Duration(liveAudioChunkDurationSeconds())*time.Second, 0)
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Splitting imported audio failed", err.Error())
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("splitting imported audio: %v", err)})
		return
	}
	for _, chunk := range chunks {
		manifest, err := json.Marshal(chunk)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("preparing audio chunk metadata: %v", err)})
			return
		}
		if err := writeRecordingAtomicFile(chunk.FilePath+".ready.json", manifest); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("saving audio chunk metadata: %v", err)})
			return
		}
	}

	finalizePayload := jobs.MeetingFinalizeAudioPayload{
		MeetingID: meeting.ID, AudioPath: audio.Path, WhisperModelPath: whisperModelPath,
	}
	finalizeData, err := json.Marshal(finalizePayload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("preparing meeting finalization: %v", err)})
		return
	}
	if err := writeRecordingAtomicFile(filepath.Join(chunkDir, "finalize.json"), finalizeData); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("saving finalization state: %v", err)})
		return
	}
	for _, chunk := range chunks {
		if _, err := handler.jobManager.EnqueueAudioChunk(c.Request.Context(), chunk, whisperModelPath); err != nil {
			_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue audio chunk", err.Error())
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing audio chunk %d: %v", chunk.Index, err)})
			return
		}
	}
	taskInfo, err := handler.jobManager.EnqueueMeetingFinalizeAudio(c.Request.Context(), finalizePayload)
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue meeting finalization", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing meeting finalization: %v", err)})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"id":                  recording.ID,
		"meeting_id":          meeting.ID,
		"filename":            recording.Filename,
		"size":                recording.Size,
		"status":              "PROCESSING",
		"processing_status":   "PROCESSING",
		"processing_progress": 10,
		"current_step":        "Transcribing audio chunks",
		"job_id":              taskInfo.ID,
		"message":             "Recording uploaded; transcript chunks are being processed progressively",
	})
}

func SummaryTexts(analyses []services.MeetingAnalysis) []string {
	texts := make([]string, 0, len(analyses))
	for _, analysis := range analyses {
		if analysis.Summary != "" {
			texts = append(texts, analysis.Summary)
		}
	}
	return texts
}

func (handler *RecordingHandler) GenerateAIResults(c *gin.Context) {
	meetingID, ok := parseUUID(c, "id")
	if !ok {
		return
	}

	merged_segments, err := handler.transcription.GenerateTranscriptFromLocalFile(c.Request.Context(), meetingID)

	chunks := handler.transcription.ChunkTranscript(merged_segments, 180.0, meetingID)
	for i, chunk := range chunks {
		println("Chunk", i+1)
		println("Start:", chunk.Start)
		println("End:", chunk.End)
		println("Formatted Chunk:")
		println(services.FormatChunk(chunk))
	}

	audioID := meetingID.String()

	summarizationResult, err := handler.transcription.SummarizeTranscripts(chunks, audioID, meetingID)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("summarizing transcript: %v", err)})
		return
	}

	var summaries []string

	for i, analysis := range summarizationResult {
		println("Summary for Chunk", i+1)
		println("Summary:", analysis.Summary)
		println("Action Items:", analysis.ActionItems)
		println("Decisions:", analysis.Decisions)

		if analysis.Summary != "" {
			summaries = append(summaries, analysis.Summary)
		}

		decision_results, err := handler.meetings.ListMeetingDecisions(c.Request.Context(), meetingID)
		if err != nil {
			fmt.Printf("Error getting meeting decision results %s", err)
		}
		if len(decision_results) > 0 {
			fmt.Println("Decision results is already in db")

		} else {
			for _, decision := range analysis.Decisions {
				if _, err := handler.meetings.CreateMeetingDecision(c.Request.Context(), repository.MeetingDecision{
					MeetingID:        meetingID,
					Decision:         decision.Text,
					TimestampSeconds: decision.Timestamp,
				}); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("saving meeting decision: %v", err)})
					return
				}
			}
		}

		actionItem_results, err := handler.meetings.ListMeetingActionItems(c.Request.Context(), meetingID)
		if err != nil {
			fmt.Printf("Error getting action items results %s", err)
		}
		if len(actionItem_results) > 0 {
			fmt.Println("Action item results is already in db")
		} else {
			for _, actionItem := range analysis.ActionItems {
				assignee := ""
				if actionItem.Assignee != nil {
					assignee = *actionItem.Assignee
				}
				if _, err := handler.meetings.CreateMeetingActionItem(c.Request.Context(), repository.MeetingActionItem{
					MeetingID:        meetingID,
					Task:             actionItem.Task,
					Assignee:         assignee,
					TimestampSeconds: actionItem.Timestamp,
				}); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("saving meeting action item: %v", err)})
					return
				}
			}
		}
	}

	summary, err := handler.transcription.SummaryAllSummaryChunks(summaries)
	fmt.Println("Final summary:", summary)

	if err := handler.meetings.AddSummary(c.Request.Context(), meetingID, summary); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("saving meeting summary: %v", err)})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"meeting_id": meetingID,
		"summary":    summary,
		"message":    "AI results generated successfully",
	})
}

func (handler *RecordingHandler) RetryTranscriptPersistence(c *gin.Context) {
	meetingID, ok := parseUUID(c, "id")
	if !ok {
		return
	}

	meeting, err := handler.meetings.GetMeeting(c.Request.Context(), meetingID)
	if err != nil {
		respondNotFoundOrError(c, err)
		return
	}
	organizationID, err := getOrganizationID(c)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	if meeting.OrganizationId != organizationID {
		c.JSON(http.StatusNotFound, gin.H{"error": "meeting not found"})
		return
	}

	if err := handler.transcription.RetryTranscriptPersistence(c.Request.Context(), meetingID); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, gin.H{"error": "saved transcript file not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("retrying transcript persistence: %v", err)})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"meeting_id": meetingID,
		"message":    "Transcript segments saved successfully",
	})
}

func requestedRecordingMeetingID(value string) (uuid.UUID, error) {
	if strings.TrimSpace(value) == "" {
		return uuid.New(), nil
	}
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, fmt.Errorf("meeting_id must be a valid UUID")
	}
	return id, nil
}

func (handler *RecordingHandler) MeetingBotRecording(c *gin.Context) {
	var request struct {
		MeetURL    string `json:"meet_url" binding:"required"`
		BotName    string `json:"bot_name"`
		MaxMinutes int    `json:"max_minutes"`
		MeetingID  string `json:"meeting_id"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "meet_url is required"})
		return
	}

	meetURL, err := handler.meetBot.ValidateMeetURL(request.MeetURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if request.MaxMinutes == 0 {
		request.MaxMinutes = services.DefaultMeetBotMaxMinutes
	}
	if request.MaxMinutes < 1 || request.MaxMinutes > services.MaxMeetBotMaxMinutes {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("max_minutes must be between 1 and %d", services.MaxMeetBotMaxMinutes),
		})
		return
	}
	request.BotName = strings.TrimSpace(request.BotName)
	if request.BotName == "" {
		request.BotName = services.DefaultMeetBotName
	}

	organizationID, err := getOrganizationID(c)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	repoRoot, err := handler.meetBot.FindMeetBotRepoRoot()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	recordingsDir := os.Getenv("RECORDINGS_DIR")
	if recordingsDir == "" {
		recordingsDir = filepath.Join(repoRoot, "recordings")
	} else if !filepath.IsAbs(recordingsDir) {
		recordingsDir = filepath.Join(repoRoot, recordingsDir)
	}
	if err := os.MkdirAll(recordingsDir, 0o755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating recordings directory: %v", err)})
		return
	}

	meetingID, err := requestedRecordingMeetingID(request.MeetingID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	outputPath := filepath.Join(recordingsDir, "meet-"+meetingID.String()+".wav")
	chunkDir := filepath.Join(repoRoot, "audio", "live_chunks", meetingID.String())
	defer os.Remove(outputPath)
	defer os.Remove(outputPath + ".webm")
	// defer os.Remove(outputPath + ".participants.json")

	startedAt := time.Now()
	meetCode, err := handler.meetBot.MeetCodeFromURL(meetURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("reading Meet code: %v", err)})
		return
	}
	title := "Google Meet " + meetCode
	meeting, err := handler.meetings.CreateMeetingWithStatus(c.Request.Context(), repository.Meeting{
		ID: meetingID, Title: title, StartedAt: startedAt, EndedAt: startedAt,
		AudioPath: outputPath, OrganizationId: organizationID,
		ProcessingStatus: "RECORDING", ProcessingProgress: 0, CurrentStep: "Recording meeting",
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating meeting: %v", err)})
		return
	}
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Preparing audio chunks failed", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating live chunk directory: %v", err)})
		return
	}
	chunkSeconds := 300
	if raw := os.Getenv("AUDIO_CHUNK_DURATION_SECONDS"); raw != "" {
		if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed >= 30 && parsed <= 3600 {
			chunkSeconds = parsed
		}
	}
	watchCtx, stopWatching := context.WithCancel(context.Background())
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- watchLiveAudioChunks(watchCtx, chunkDir, os.Getenv("WHISPER_MODEL_PATH"), handler.jobManager)
	}()
	botErr := handler.meetBot.RunMeetBotWithChunks(c.Request.Context(), repoRoot, outputPath, meetURL, request.BotName, request.MaxMinutes, meetingID.String(), chunkDir, chunkSeconds)
	stopWatching()
	watchErr := <-watchDone
	if botErr != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Recording Google Meet failed", botErr.Error())
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("recording Google Meet: %v", botErr)})
		return
	}
	if watchErr != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Queueing live audio chunks failed", watchErr.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("queueing live audio chunks: %v", watchErr)})
		return
	}
	if info, err := os.Stat(outputPath); err != nil || info.IsDir() || info.Size() == 0 {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Recording produced no audio", "Meet bot finished without producing an audio recording")
		c.JSON(http.StatusBadGateway, gin.H{"error": "Meet bot finished without producing an audio recording"})
		return
	}

	audio, err := handler.audio.ExtractAudio(c.Request.Context(), outputPath)
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Processing Meet audio failed", err.Error())
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("processing Meet audio: %v", err)})
		return
	}
	if err := os.Remove(outputPath); err != nil && !os.IsNotExist(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("cleaning up Meet recording: %v", err)})
		return
	}

	endedAt := startedAt.Add(audio.Duration)
	meeting, err = handler.meetings.UpdateMeeting(c.Request.Context(), repository.Meeting{
		ID: meeting.ID, Title: title, StartedAt: startedAt, EndedAt: endedAt,
		DurationSeconds: audio.Duration.Seconds(), AudioPath: audio.Path,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("updating completed meeting: %v", err)})
		return
	}
	if _, err := handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "PROCESSING", 10, "Processing completed audio chunks", ""); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("updating meeting status: %v", err)})
		return
	}
	// Ingest participants from the bot's sidecar JSON.
	handler.ingestParticipants(c, outputPath, meeting.ID)
	readyChunks, err := filepath.Glob(filepath.Join(chunkDir, "*_chunk_*.wav.ready.json"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("checking live audio chunks: %v", err)})
		return
	}
	if len(readyChunks) == 0 {
		// Preserve the existing full-recording path if live decoding produced no chunks.
		taskInfo, err := handler.jobManager.EnqueueMeetingProcess(c.Request.Context(), jobs.MeetingProcessPayload{
			MeetingID: meeting.ID, AudioPath: audio.Path, WhisperModelPath: os.Getenv("WHISPER_MODEL_PATH"),
		})
		if err != nil {
			_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue whole-recording fallback", err.Error())
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing whole-recording fallback: %v", err)})
			return
		}
		c.JSON(http.StatusAccepted, gin.H{
			"meeting_id": meeting.ID, "meet_url": meetURL, "status": "PROCESSING",
			"processing_status": "PROCESSING", "processing_progress": 10,
			"current_step": "Transcribing complete recording", "job_id": taskInfo.ID,
			"duration_seconds": audio.Duration.Seconds(),
			"message":          "Live chunking was unavailable; the complete recording was queued for processing",
		})
		return
	}

	finalizePayload := jobs.MeetingFinalizeAudioPayload{MeetingID: meeting.ID, AudioPath: audio.Path, WhisperModelPath: os.Getenv("WHISPER_MODEL_PATH")}
	finalizeData, err := json.Marshal(finalizePayload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("preparing meeting finalization: %v", err)})
		return
	}
	finalizePath := filepath.Join(chunkDir, "finalize.json")
	if err := writeRecordingAtomicFile(finalizePath, finalizeData); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("saving finalization state: %v", err)})
		return
	}
	taskInfo, err := handler.jobManager.EnqueueMeetingFinalizeAudio(c.Request.Context(), finalizePayload)
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue finalization", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing finalization: %v", err)})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"meeting_id": meeting.ID, "meet_url": meetURL, "status": "PROCESSING",
		"processing_status": "PROCESSING", "processing_progress": 10,
		"current_step": "Processing completed audio chunks", "job_id": taskInfo.ID,
		"duration_seconds": audio.Duration.Seconds(),
		"message":          "Transcript chunks were processed during the meeting; final speakers and summary are queued",
	})
	return

}

func watchLiveAudioChunks(ctx context.Context, chunkDir, modelPath string, manager *jobs.JobManager) error {
	processReady := func(enqueueCtx context.Context) error {
		readyFiles, err := filepath.Glob(filepath.Join(chunkDir, "*_chunk_*.wav.ready.json"))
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
				return fmt.Errorf("reading chunk manifest %s: %w", readyPath, err)
			}
			if _, err := os.Stat(chunk.FilePath + ".done"); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return fmt.Errorf("checking completion marker for chunk %d: %w", chunk.Index, err)
			}
			if _, err := manager.EnqueueAudioChunk(enqueueCtx, chunk, modelPath); err != nil {
				return fmt.Errorf("queueing audio chunk %d: %w", chunk.Index, err)
			}
		}
		return nil
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if err := processReady(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return processReady(flushCtx)
		case <-ticker.C:
		}
	}
}

func liveAudioChunkDurationSeconds() int {
	seconds := 300
	if raw := os.Getenv("AUDIO_CHUNK_DURATION_SECONDS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 30 && parsed <= 3600 {
			seconds = parsed
		}
	}
	return seconds
}

func writeRecordingAtomicFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (handler *RecordingHandler) finishLiveBotRecording(c *gin.Context, meeting repository.Meeting, startedAt time.Time, title, outputPath, chunkDir, platformURL, urlKey, platformName string) {
	audio, err := handler.audio.ExtractAudio(c.Request.Context(), outputPath)
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Processing "+platformName+" audio failed", err.Error())
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("processing %s audio: %v", platformName, err)})
		return
	}
	if err := os.Remove(outputPath); err != nil && !os.IsNotExist(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("cleaning up %s recording: %v", platformName, err)})
		return
	}

	endedAt := startedAt.Add(audio.Duration)
	meeting, err = handler.meetings.UpdateMeeting(c.Request.Context(), repository.Meeting{
		ID: meeting.ID, Title: title, StartedAt: startedAt, EndedAt: endedAt,
		DurationSeconds: audio.Duration.Seconds(), AudioPath: audio.Path,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("updating completed meeting: %v", err)})
		return
	}
	if _, err := handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "PROCESSING", 10, "Processing completed audio chunks", ""); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("updating meeting status: %v", err)})
		return
	}
	handler.ingestParticipants(c, outputPath, meeting.ID)
	readyChunks, err := filepath.Glob(filepath.Join(chunkDir, "*_chunk_*.wav.ready.json"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("checking live audio chunks: %v", err)})
		return
	}
	if len(readyChunks) == 0 {
		taskInfo, err := handler.jobManager.EnqueueMeetingProcess(c.Request.Context(), jobs.MeetingProcessPayload{
			MeetingID: meeting.ID, AudioPath: audio.Path, WhisperModelPath: os.Getenv("WHISPER_MODEL_PATH"),
		})
		if err != nil {
			_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue whole-recording fallback", err.Error())
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing whole-recording fallback: %v", err)})
			return
		}
		response := gin.H{
			"meeting_id": meeting.ID, "status": "PROCESSING", "processing_status": "PROCESSING",
			"processing_progress": 10, "current_step": "Transcribing complete recording", "job_id": taskInfo.ID,
			"duration_seconds": audio.Duration.Seconds(),
			"message":          "Live chunking was unavailable; the complete recording was queued for processing",
		}
		response[urlKey] = platformURL
		c.JSON(http.StatusAccepted, response)
		return
	}

	payload := jobs.MeetingFinalizeAudioPayload{MeetingID: meeting.ID, AudioPath: audio.Path, WhisperModelPath: os.Getenv("WHISPER_MODEL_PATH")}
	data, err := json.Marshal(payload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("preparing meeting finalization: %v", err)})
		return
	}
	if err := writeRecordingAtomicFile(filepath.Join(chunkDir, "finalize.json"), data); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("saving finalization state: %v", err)})
		return
	}
	taskInfo, err := handler.jobManager.EnqueueMeetingFinalizeAudio(c.Request.Context(), payload)
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue finalization", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing finalization: %v", err)})
		return
	}
	response := gin.H{
		"meeting_id": meeting.ID, "status": "PROCESSING", "processing_status": "PROCESSING",
		"processing_progress": 10, "current_step": "Processing completed audio chunks", "job_id": taskInfo.ID,
		"duration_seconds": audio.Duration.Seconds(),
		"message":          "Transcript chunks were processed during the meeting; final speakers and summary are queued",
	}
	response[urlKey] = platformURL
	c.JSON(http.StatusAccepted, response)
}

func (handler *RecordingHandler) TeamsBotRecording(c *gin.Context) {
	var request struct {
		TeamsURL   string `json:"teams_url" binding:"required"`
		BotName    string `json:"bot_name"`
		MaxMinutes int    `json:"max_minutes"`
		MeetingID  string `json:"meeting_id"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "teams_url is required"})
		return
	}

	teamsURL, err := handler.teamsBot.ValidateTeamsURL(request.TeamsURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if request.MaxMinutes == 0 {
		request.MaxMinutes = services.DefaultMeetBotMaxMinutes
	}
	if request.MaxMinutes < 1 || request.MaxMinutes > services.MaxMeetBotMaxMinutes {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("max_minutes must be between 1 and %d", services.MaxMeetBotMaxMinutes),
		})
		return
	}
	request.BotName = strings.TrimSpace(request.BotName)
	if request.BotName == "" {
		request.BotName = services.DefaultMeetBotName
	}

	organizationID, err := getOrganizationID(c)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	repoRoot, err := handler.teamsBot.FindTeamsBotRepoRoot()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	recordingsDir := os.Getenv("RECORDINGS_DIR")
	if recordingsDir == "" {
		recordingsDir = filepath.Join(repoRoot, "recordings")
	} else if !filepath.IsAbs(recordingsDir) {
		recordingsDir = filepath.Join(repoRoot, recordingsDir)
	}
	if err := os.MkdirAll(recordingsDir, 0o755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating recordings directory: %v", err)})
		return
	}

	meetingID, err := requestedRecordingMeetingID(request.MeetingID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	outputPath := filepath.Join(recordingsDir, "teams-"+meetingID.String()+".wav")
	chunkDir := filepath.Join(repoRoot, "audio", "live_chunks", meetingID.String())
	defer os.Remove(outputPath)
	defer os.Remove(outputPath + ".webm")
	defer os.Remove(outputPath + ".participants.json")

	startedAt := time.Now()
	title := "Microsoft Teams meeting"
	meeting, err := handler.meetings.CreateMeetingWithStatus(c.Request.Context(), repository.Meeting{
		ID: meetingID, Title: title, StartedAt: startedAt, EndedAt: startedAt,
		AudioPath: outputPath, OrganizationId: organizationID,
		ProcessingStatus: "RECORDING", ProcessingProgress: 0, CurrentStep: "Recording meeting",
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating meeting: %v", err)})
		return
	}
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Preparing audio chunks failed", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating live chunk directory: %v", err)})
		return
	}
	chunkSeconds := liveAudioChunkDurationSeconds()
	watchCtx, stopWatching := context.WithCancel(context.Background())
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- watchLiveAudioChunks(watchCtx, chunkDir, os.Getenv("WHISPER_MODEL_PATH"), handler.jobManager)
	}()
	botErr := handler.teamsBot.RunTeamsBotWithChunks(c.Request.Context(), repoRoot, outputPath, teamsURL, request.BotName, request.MaxMinutes, meetingID.String(), chunkDir, chunkSeconds)
	stopWatching()
	watchErr := <-watchDone
	if botErr != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Recording Microsoft Teams failed", botErr.Error())
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("recording Microsoft Teams: %v", botErr)})
		return
	}
	if watchErr != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Queueing live audio chunks failed", watchErr.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("queueing live audio chunks: %v", watchErr)})
		return
	}
	if info, err := os.Stat(outputPath); err != nil || info.IsDir() || info.Size() == 0 {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Recording produced no audio", "Teams bot finished without producing an audio recording")
		c.JSON(http.StatusBadGateway, gin.H{"error": "Teams bot finished without producing an audio recording"})
		return
	}
	handler.finishLiveBotRecording(c, meeting, startedAt, title, outputPath, chunkDir, teamsURL, "teams_url", "Microsoft Teams")
}

func (handler *RecordingHandler) ZoomBotRecording(c *gin.Context) {
	var request struct {
		ZoomURL    string `json:"zoom_url" binding:"required"`
		BotName    string `json:"bot_name"`
		MaxMinutes int    `json:"max_minutes"`
		MeetingID  string `json:"meeting_id"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "zoom_url is required"})
		return
	}

	zoomURL, err := handler.zoomBot.ValidateZoomURL(request.ZoomURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if request.MaxMinutes == 0 {
		request.MaxMinutes = services.DefaultMeetBotMaxMinutes
	}
	if request.MaxMinutes < 1 || request.MaxMinutes > services.MaxMeetBotMaxMinutes {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("max_minutes must be between 1 and %d", services.MaxMeetBotMaxMinutes),
		})
		return
	}
	request.BotName = strings.TrimSpace(request.BotName)
	if request.BotName == "" {
		request.BotName = services.DefaultMeetBotName
	}

	organizationID, err := getOrganizationID(c)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	repoRoot, err := handler.zoomBot.FindZoomBotRepoRoot()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	recordingsDir := os.Getenv("RECORDINGS_DIR")
	if recordingsDir == "" {
		recordingsDir = filepath.Join(repoRoot, "recordings")
	} else if !filepath.IsAbs(recordingsDir) {
		recordingsDir = filepath.Join(repoRoot, recordingsDir)
	}
	if err := os.MkdirAll(recordingsDir, 0o755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating recordings directory: %v", err)})
		return
	}

	meetingID, err := requestedRecordingMeetingID(request.MeetingID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	outputPath := filepath.Join(recordingsDir, "zoom-"+meetingID.String()+".wav")
	chunkDir := filepath.Join(repoRoot, "audio", "live_chunks", meetingID.String())
	defer os.Remove(outputPath)
	defer os.Remove(outputPath + ".webm")
	defer os.Remove(outputPath + ".participants.json")

	startedAt := time.Now()
	zoomMeetingID, err := handler.zoomBot.ZoomMeetingID(zoomURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("reading Zoom meeting ID: %v", err)})
		return
	}
	title := "Zoom meeting " + zoomMeetingID
	meeting, err := handler.meetings.CreateMeetingWithStatus(c.Request.Context(), repository.Meeting{
		ID: meetingID, Title: title, StartedAt: startedAt, EndedAt: startedAt,
		AudioPath: outputPath, OrganizationId: organizationID,
		ProcessingStatus: "RECORDING", ProcessingProgress: 0, CurrentStep: "Recording meeting",
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating meeting: %v", err)})
		return
	}
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Preparing audio chunks failed", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating live chunk directory: %v", err)})
		return
	}
	watchCtx, stopWatching := context.WithCancel(context.Background())
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- watchLiveAudioChunks(watchCtx, chunkDir, os.Getenv("WHISPER_MODEL_PATH"), handler.jobManager)
	}()
	botErr := handler.zoomBot.RunZoomBotWithChunks(c.Request.Context(), repoRoot, outputPath, zoomURL, request.BotName, request.MaxMinutes, meetingID.String(), chunkDir, liveAudioChunkDurationSeconds())
	stopWatching()
	watchErr := <-watchDone
	if botErr != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Recording Zoom failed", botErr.Error())
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("recording Zoom: %v", botErr)})
		return
	}
	if watchErr != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Queueing live audio chunks failed", watchErr.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("queueing live audio chunks: %v", watchErr)})
		return
	}
	if info, err := os.Stat(outputPath); err != nil || info.IsDir() || info.Size() == 0 {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Recording produced no audio", "Zoom bot finished without producing an audio recording")
		c.JSON(http.StatusBadGateway, gin.H{"error": "Zoom bot finished without producing an audio recording"})
		return
	}
	handler.finishLiveBotRecording(c, meeting, startedAt, title, outputPath, chunkDir, zoomURL, "zoom_url", "Zoom")
}

type botParticipantRecord struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	JoinedAt string `json:"joined_at"`
	LeftAt   string `json:"left_at,omitempty"`
}

func (handler *RecordingHandler) ingestParticipants(c *gin.Context, outputPath string, meetingID uuid.UUID) {
	sidecarPath := outputPath + ".participants.json"
	data, err := os.ReadFile(sidecarPath)
	if err != nil {
		return
	}

	var participants []botParticipantRecord
	if err := json.Unmarshal(data, &participants); err != nil {
		return
	}

	for _, p := range participants {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		joinedAt := time.Now()
		if p.JoinedAt != "" {
			if t, err := time.Parse(time.RFC3339, p.JoinedAt); err == nil {
				joinedAt = t
			}
		}
		var leftAt time.Time
		if p.LeftAt != "" {
			if t, err := time.Parse(time.RFC3339, p.LeftAt); err == nil {
				leftAt = t
			}
		}
		role := strings.TrimSpace(p.Role)
		if role == "" {
			role = "participant"
		}
		_, _ = handler.meetings.CreateMeetingParticipant(c.Request.Context(), repository.MeetingParticipant{
			MeetingID: meetingID,
			Name:      name,
			Role:      role,
			JoinedAt:  joinedAt,
			LeftAt:    leftAt,
		})
	}
}
