package config

import (
	"fmt"
	"os"

	logClient "github.com/EsanSamuel/sensory/LogClient"
)

func InitLogger() *logClient.Client {
	apiKey := os.Getenv("SENSORY_API_KEY")
	if apiKey == "" {
		fmt.Println("Sensory telemetry disabled (no SENSORY_API_KEY set)")
		return logClient.NewNoOp()
	}

	logger, err := logClient.New(apiKey)
	if err != nil {
		fmt.Println("Logger connection failed!", err)
		return logClient.NewNoOp()
	}

	fmt.Println("Logger connected successfully")
	return logger
}