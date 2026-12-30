# AI settings implementation plan

The Go server loads environment and `.env` settings at startup in `internal/config`. `internal/llm` already calls Ollama and Gemini. PostgreSQL uses a pgx pool, Redis runs the Asynq workers, and the transcription and diarization packages invoke the existing Whisper and Python integrations. The React desktop settings live in `App.jsx`.

1. Extend the existing Ollama client with model discovery, information and download management.
2. Persist nonsecret generation preferences locally, with environment settings taking precedence on restart. Keep the existing embedding configuration until a reindex workflow is available.
3. Add on-demand CPU, memory, disk and optional NVIDIA hardware information using the existing gopsutil dependency.
4. Add settings panels using the existing desktop design and test the new components.

Database and Redis connection changes, credential management and security review are outside this implementation. No database migration is required for the model preference file.

## Current behavior

Open **Settings → AI & models** to inspect installed Ollama models, view metadata, start or cancel downloads, delete unused models, and save generation preferences. Restart the backend to apply saved preferences. `OLLAMA_MODEL` and `RAG_OLLAMA_MODEL` override saved choices when set. `AI_MODEL_SETTINGS_FILE` selects the nonsecret JSON preference file, defaulting to `./data/ai-models.json` relative to the backend working directory. `OLLAMA_BASE_URL` selects the Ollama instance at startup.

**Hardware & performance** samples CPU, RAM and the backend working directory's disk on demand. NVIDIA information is available when `nvidia-smi` is installed. Memory warnings use model file size as a rough estimate and cannot predict runtime memory requirements.

## API

All paths are under `/api/v1/settings`.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/models` | Installed models, active and saved preferences |
| GET | `/models/info?name=...` | Ollama model metadata and capabilities |
| POST | `/models/pulls` | Start a download with `{"name":"model"}` |
| GET | `/models/pulls/:id` | Download state and current progress |
| DELETE | `/models/pulls/:id` | Cancel a download |
| DELETE | `/models?name=...` | Delete an unused model |
| PUT | `/models/preferences` | Save `{"generation":"model","rag":"model"}` |
| GET | `/hardware` | On-demand hardware snapshot |

Download jobs are held in memory and do not survive a backend restart. The current implementation supports Ollama model management and generation preferences. Embedding model changes, reindexing, OpenAI-compatible providers, database and Redis settings, and a full infrastructure dashboard remain unimplemented. Existing database schemas are unchanged.

Run `go test ./internal/llm ./internal/modelsettings ./internal/hardware ./internal/handlers ./internal/router ./cmd` from the backend directory. Run `npm.cmd run build` from `desktop/client/frontend` on Windows.
