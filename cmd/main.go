package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"example.com/internal/config"
	"example.com/internal/db"
	"example.com/internal/db/sqlc"
	"example.com/internal/handlers"
	"example.com/internal/jobs"
	"example.com/internal/llm"
	"example.com/internal/repository"
	"example.com/internal/router"
	"example.com/internal/services"
	dbservices "example.com/internal/services/db"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		panic(err)
	}
	s := cfg.Server
	serverAddr := fmt.Sprintf(":%s", s.Port)

	storageDir := os.Getenv("RECORDINGS_DIR")
	if storageDir == "" {
		storageDir = "./recordings"
	}

	maxSize := int64(500 * 1024 * 1024)
	if value := os.Getenv("MAX_RECORDING_BYTES"); value != "" {
		if parsed, err := strconv.ParseInt(value, 10, 64); err == nil && parsed > 0 {
			maxSize = parsed
		}
	}

	LOGGER := config.InitLogger()

	dbPool, err := db.InitDatabase(&cfg.Database)
	if err != nil {
		fmt.Printf("error initializing database: %v\n", err)
		return
	}
	defer dbPool.Close()

	// Initialize LLM service (Ollama or Gemini based on .env)
	llmService, err := llm.NewLLMService(cfg.LLM)
	if err != nil {
		fmt.Printf("error initializing LLM service (%s): %v\n", cfg.LLM.Provider, err)
		return
	}
	fmt.Printf("Initialized LLM Provider: %s\n", cfg.LLM.Provider)

	// repositories
	authRepository := repository.NewAuthRepository(dbPool)
	meetingRepository := repository.NewMeetingRepository(dbPool)
	transcriptRepository := repository.NewTranscriptRepository(dbPool)
	vectorRepository := repository.NewVectorRepository(dbPool)
	speakerRepository := repository.NewSpeakerRepository(dbPool)

	// services
	fileService := services.NewFileService(storageDir, maxSize)
	audioService := services.NewAudioService("", 5*time.Minute)
	meetBotService := services.NewGoogleMeetBotService()
	teamsBotService := services.NewTeamsBotService()
	zoomBotService := services.NewZoomBotService()
	transcribeService := services.NewTranscribeService(llmService, vectorRepository, transcriptRepository, meetingRepository, speakerRepository, cfg.Transcription)
	meetingService := dbservices.NewMeetingService(meetingRepository)
	transcriptService := dbservices.NewTranscriptService(transcriptRepository)
	authService := dbservices.NewAuthService(dbPool, authRepository)
	//speakerService := dbservices.NewSpeakerService(speakerRepository)

	// background asynchronous processing via Asynq & Redis
	jobManager := jobs.NewJobManager(cfg, transcribeService, meetingService, transcriptService, LOGGER)
	if err := jobManager.Start(); err != nil {
		fmt.Printf("ERROR: background job worker unavailable; Redis is required for transcription: %v\n", err)
		return
	}
	defer jobManager.Shutdown()
	fmt.Println("Started background job worker (Asynq/Redis)")

	// handlers
	authHandler := handlers.NewAuthHandler(authService)
	recordingHandler := handlers.NewRecordingHandler(fileService, audioService, transcribeService, meetingService, transcriptService, jobManager, meetBotService, teamsBotService, zoomBotService, LOGGER)
	meetingHandler := handlers.NewMeetingHandler(meetingService)
	transcriptHandler := handlers.NewTranscriptHandler(transcriptService, transcribeService)

	fmt.Printf("Starting HTTP server on %s ...\n", serverAddr)
	if err := router.New(sqlc.New(dbPool), authHandler, recordingHandler, meetingHandler, transcriptHandler).Run(serverAddr); err != nil {
		panic(err)
	}
}

// migrate -path internal/db/migrations -database "env" up
