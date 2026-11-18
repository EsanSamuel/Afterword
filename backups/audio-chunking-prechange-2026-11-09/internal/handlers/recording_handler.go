package handlers

import (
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

	chunker, err := services.NewAudioChunker(
		meetingID.String(),
		"./audio/chunks",
		16000,         // Sample rate
		1,             // Mono
		16,            // Bits per sample
		5*time.Minute, // Chunk duration
	)
	if err != nil {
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
		ProcessingStatus:   "QUEUED",
		ProcessingProgress: 0,
		CurrentStep:        "Queued for processing",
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

	taskInfo, err := handler.jobManager.EnqueueMeetingProcess(c.Request.Context(), jobs.MeetingProcessPayload{
		MeetingID:        meeting.ID,
		AudioPath:        audio.Path,
		WhisperModelPath: whisperModelPath,
	})
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue task", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing processing task: %v", err)})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"id":                  recording.ID,
		"meeting_id":          meeting.ID,
		"filename":            recording.Filename,
		"size":                recording.Size,
		"status":              "QUEUED",
		"processing_status":   "QUEUED",
		"processing_progress": 0,
		"current_step":        "Queued for processing",
		"job_id":              taskInfo.ID,
		"message":             "Recording uploaded and queued for processing",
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

func (handler *RecordingHandler) MeetingBotRecording(c *gin.Context) {
	var request struct {
		MeetURL    string `json:"meet_url" binding:"required"`
		BotName    string `json:"bot_name"`
		MaxMinutes int    `json:"max_minutes"`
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

	meetingID := uuid.New()
	outputPath := filepath.Join(recordingsDir, "meet-"+meetingID.String()+".wav")
	defer os.Remove(outputPath)
	defer os.Remove(outputPath + ".webm")
	// defer os.Remove(outputPath + ".participants.json")

	startedAt := time.Now()
	if err := handler.meetBot.RunMeetBot(c.Request.Context(), repoRoot, outputPath, meetURL, request.BotName, request.MaxMinutes); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("recording Google Meet: %v", err)})
		return
	}
	if info, err := os.Stat(outputPath); err != nil || info.IsDir() || info.Size() == 0 {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Meet bot finished without producing an audio recording"})
		return
	}

	audio, err := handler.audio.ExtractAudio(c.Request.Context(), outputPath)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("processing Meet audio: %v", err)})
		return
	}
	if err := os.Remove(outputPath); err != nil && !os.IsNotExist(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("cleaning up Meet recording: %v", err)})
		return
	}

	endedAt := startedAt.Add(audio.Duration)
	meetCode, err := handler.meetBot.MeetCodeFromURL(meetURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("reading Meet code: %v", err)})
		return
	}
	title := "Google Meet " + meetCode
	meeting, err := handler.meetings.CreateMeetingWithStatus(c.Request.Context(), repository.Meeting{
		ID:                 meetingID,
		Title:              title,
		StartedAt:          startedAt,
		EndedAt:            endedAt,
		DurationSeconds:    audio.Duration.Seconds(),
		AudioPath:          audio.Path,
		OrganizationId:     organizationID,
		ProcessingStatus:   "QUEUED",
		ProcessingProgress: 0,
		CurrentStep:        "Queued for processing",
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating meeting: %v", err)})
		return
	}

	// Ingest participants from the bot's sidecar JSON
	handler.ingestParticipants(c, outputPath, meeting.ID)

	taskInfo, err := handler.jobManager.EnqueueMeetingProcess(c.Request.Context(), jobs.MeetingProcessPayload{
		MeetingID:        meeting.ID,
		AudioPath:        audio.Path,
		WhisperModelPath: os.Getenv("WHISPER_MODEL_PATH"),
	})
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue task", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing processing task: %v", err)})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"meeting_id":          meeting.ID,
		"meet_url":            meetURL,
		"status":              "QUEUED",
		"processing_status":   "QUEUED",
		"processing_progress": 0,
		"current_step":        "Queued for processing",
		"job_id":              taskInfo.ID,
		"duration_seconds":    audio.Duration.Seconds(),
		"message":             "Meet recording captured and queued for transcription and summarization",
	})
}

func (handler *RecordingHandler) TeamsBotRecording(c *gin.Context) {
	var request struct {
		TeamsURL   string `json:"teams_url" binding:"required"`
		BotName    string `json:"bot_name"`
		MaxMinutes int    `json:"max_minutes"`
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

	meetingID := uuid.New()
	outputPath := filepath.Join(recordingsDir, "teams-"+meetingID.String()+".wav")
	defer os.Remove(outputPath)
	defer os.Remove(outputPath + ".webm")
	defer os.Remove(outputPath + ".participants.json")

	startedAt := time.Now()
	if err := handler.teamsBot.RunTeamsBot(c.Request.Context(), repoRoot, outputPath, teamsURL, request.BotName, request.MaxMinutes); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("recording Microsoft Teams: %v", err)})
		return
	}
	if info, err := os.Stat(outputPath); err != nil || info.IsDir() || info.Size() == 0 {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Teams bot finished without producing an audio recording"})
		return
	}

	audio, err := handler.audio.ExtractAudio(c.Request.Context(), outputPath)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("processing Teams audio: %v", err)})
		return
	}
	if err := os.Remove(outputPath); err != nil && !os.IsNotExist(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("cleaning up Teams recording: %v", err)})
		return
	}

	meeting, err := handler.meetings.CreateMeetingWithStatus(c.Request.Context(), repository.Meeting{
		ID:                 meetingID,
		Title:              "Microsoft Teams meeting",
		StartedAt:          startedAt,
		EndedAt:            startedAt.Add(audio.Duration),
		DurationSeconds:    audio.Duration.Seconds(),
		AudioPath:          audio.Path,
		OrganizationId:     organizationID,
		ProcessingStatus:   "QUEUED",
		ProcessingProgress: 0,
		CurrentStep:        "Queued for processing",
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating meeting: %v", err)})
		return
	}

	// Ingest participants from the bot's sidecar JSON
	handler.ingestParticipants(c, outputPath, meeting.ID)

	taskInfo, err := handler.jobManager.EnqueueMeetingProcess(c.Request.Context(), jobs.MeetingProcessPayload{
		MeetingID:        meeting.ID,
		AudioPath:        audio.Path,
		WhisperModelPath: os.Getenv("WHISPER_MODEL_PATH"),
	})
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue task", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing processing task: %v", err)})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"meeting_id":          meeting.ID,
		"teams_url":           teamsURL,
		"status":              "QUEUED",
		"processing_status":   "QUEUED",
		"processing_progress": 0,
		"current_step":        "Queued for processing",
		"job_id":              taskInfo.ID,
		"duration_seconds":    audio.Duration.Seconds(),
		"message":             "Teams recording captured and queued for transcription and summarization",
	})
}

func (handler *RecordingHandler) ZoomBotRecording(c *gin.Context) {
	var request struct {
		ZoomURL    string `json:"zoom_url" binding:"required"`
		BotName    string `json:"bot_name"`
		MaxMinutes int    `json:"max_minutes"`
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

	meetingID := uuid.New()
	outputPath := filepath.Join(recordingsDir, "zoom-"+meetingID.String()+".wav")
	defer os.Remove(outputPath)
	defer os.Remove(outputPath + ".webm")
	defer os.Remove(outputPath + ".participants.json")

	startedAt := time.Now()
	if err := handler.zoomBot.RunZoomBot(c.Request.Context(), repoRoot, outputPath, zoomURL, request.BotName, request.MaxMinutes); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("recording Zoom: %v", err)})
		return
	}
	if info, err := os.Stat(outputPath); err != nil || info.IsDir() || info.Size() == 0 {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Zoom bot finished without producing an audio recording"})
		return
	}

	audio, err := handler.audio.ExtractAudio(c.Request.Context(), outputPath)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("processing Zoom audio: %v", err)})
		return
	}
	if err := os.Remove(outputPath); err != nil && !os.IsNotExist(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("cleaning up Zoom recording: %v", err)})
		return
	}

	zoomMeetingID, err := handler.zoomBot.ZoomMeetingID(zoomURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("reading Zoom meeting ID: %v", err)})
		return
	}
	meeting, err := handler.meetings.CreateMeetingWithStatus(c.Request.Context(), repository.Meeting{
		ID:                 meetingID,
		Title:              "Zoom meeting " + zoomMeetingID,
		StartedAt:          startedAt,
		EndedAt:            startedAt.Add(audio.Duration),
		DurationSeconds:    audio.Duration.Seconds(),
		AudioPath:          audio.Path,
		OrganizationId:     organizationID,
		ProcessingStatus:   "QUEUED",
		ProcessingProgress: 0,
		CurrentStep:        "Queued for processing",
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("creating meeting: %v", err)})
		return
	}

	handler.ingestParticipants(c, outputPath, meeting.ID)
	taskInfo, err := handler.jobManager.EnqueueMeetingProcess(c.Request.Context(), jobs.MeetingProcessPayload{
		MeetingID:        meeting.ID,
		AudioPath:        audio.Path,
		WhisperModelPath: os.Getenv("WHISPER_MODEL_PATH"),
	})
	if err != nil {
		_, _ = handler.meetings.UpdateMeetingProcessingStatus(c.Request.Context(), meeting.ID, "FAILED", 0, "Failed to enqueue task", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("enqueuing processing task: %v", err)})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"meeting_id":          meeting.ID,
		"zoom_url":            zoomURL,
		"status":              "QUEUED",
		"processing_status":   "QUEUED",
		"processing_progress": 0,
		"current_step":        "Queued for processing",
		"job_id":              taskInfo.ID,
		"duration_seconds":    audio.Duration.Seconds(),
		"message":             "Zoom recording captured and queued for transcription and summarization",
	})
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
