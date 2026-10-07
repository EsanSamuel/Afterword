package handlers

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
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
	Logger *logClient.Client,
) *RecordingHandler {
	return &RecordingHandler{
		files:         files,
		audio:         audio,
		transcription: transcription,
		meetings:      meetings,
		transcripts:   transcripts,
		jobManager:    jobManager,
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
