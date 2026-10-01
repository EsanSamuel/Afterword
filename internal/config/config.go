package config

import (
	"os"

	"github.com/joho/godotenv"
)

type Config struct {
	Database      DatabaseConfig
	Redis         RedisConfig
	Server        ServerConfig
	LLM           LLMConfig
	Transcription TranscriptionConfig
}

type ServerConfig struct {
	Port string
	Env  string
}

type DatabaseConfig struct {
	Url      string
	Host     string
	Port     string
	DB       string
	User     string
	DBName   string
	SSLMode  string
	Password string
}

type RedisConfig struct {
	Host     string
	Port     string
	Password string
	DB       int
}

type LLMConfig struct {
	Provider         string // "ollama" or "gemini"
	OllamaBaseURL    string
	OllamaModel      string
	OllamaEmbedModel string
	GeminiAPIKey     string
	GeminiModel      string
}

type TranscriptionConfig struct {
	Provider         string // "whisper"
	Model            string // "base", "tiny", etc.
	WhisperCLIPath   string
	WhisperModelPath string
}

func LoadConfig() (*Config, error) {
	_ = godotenv.Load()
	return &Config{
		Database: DatabaseConfig{
			Url:      getEnv("DB_URL", ""),
			Host:     getEnv("DB_HOST", "localhost"),
			Password: getEnv("DB_PASSWORD", ""),
			Port:     getEnv("DB_PORT", "5432"),
			DB:       getEnv("DB_NAME", "meeting_notes"),
			User:     getEnv("DB_USER", "postgres"),
			DBName:   getEnv("DB_NAME", "meeting_notes"),
			SSLMode:  getEnv("DB_SSL_MODE", "disable"),
		},
		Redis: RedisConfig{
			Host:     getEnv("REDIS_HOST", "localhost"),
			Port:     getEnv("REDIS_PORT", "6379"),
			Password: getEnv("REDIS_PASSWORD", ""),
		},
		Server: ServerConfig{
			Port: getEnv("SERVER_PORT", "8080"),
			Env:  getEnv("SERVER_ENV", "development"),
		},
		LLM: LLMConfig{
			Provider:         getEnv("LLM_PROVIDER", "ollama"),
			OllamaBaseURL:    getEnv("OLLAMA_BASE_URL", "http://localhost:11434"),
			OllamaModel:      getEnv("OLLAMA_MODEL", "llama3.1"),
			OllamaEmbedModel: getEnv("OLLAMA_EMBED_MODEL", "all-minilm"),
			GeminiAPIKey:     getEnv("GEMINI_API_KEY", ""),
			GeminiModel:      getEnv("GEMINI_MODEL", "gemini-2.5-pro"),
		},
		Transcription: TranscriptionConfig{
			Provider:         getEnv("TRANSCRIPTION_PROVIDER", "whisper"),
			Model:            getEnv("WHISPER_MODEL", "base"),
			WhisperCLIPath:   getEnv("WHISPER_CLI_PATH", ""),
			WhisperModelPath: getEnv("WHISPER_MODEL_PATH", ""),
		},
	}, nil
}

func getEnv(key string, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
