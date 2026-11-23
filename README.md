# AI Note Taker

**AI Note Taker** (also referred to as *Afterword*) is an intelligent, local-first meeting intelligence and transcription platform. It ingests audio or video recordings, extracts and standardizes audio, transcribes speech with hardware-accelerated local models, identifies distinct speakers, and leverages AI to generate timestamped transcripts, structured action items, decisions, vector embeddings, and executive meeting summaries.

> For an in-depth architectural breakdown, sequence diagrams, and database entity relationships, see [architecture.md](architecture.md).
> For the meeting bot capture flow and its backend integration, see [meetbot/architecture.md](meetbot/architecture.md).

---

## Key Features

- **Local High-Performance Speech-to-Text:** Transcribes audio locally using `whisper.cpp` (C++ GGML) or `faster-whisper`, eliminating cloud transcription latency and per-minute transcription costs.
- **Neural Speaker Diarization:** Identifies speaker boundaries and turns using `pyannote.audio` 3.1 with graceful single-speaker fallback.
- **Temporal Alignment:** Matches Whisper timestamp offsets with Pyannote intervals to assign speaker labels to every segment.
- **Runtime Inference Profiling:** Live telemetry measuring Whisper CPU usage, RAM RSS footprint, inference duration, and Real-Time Factor (RTF).
- **Flexible LLM Provider (Local Ollama or Cloud Gemini):** Switch between local models (**Ollama**) and cloud models (**Google Gemini**) seamlessly via `.env`.
- **Vector Embeddings & Semantic Search:** Generates 384-dimensional embeddings (via Ollama `all-minilm` or Gemini `text-embedding-004`) stored in PostgreSQL using `pgvector` for semantic transcript search and RAG Q&A.
- **Action Items & Decisions Extraction:** Analyzes transcript chunks in parallel using your configured LLM to extract concrete decisions and action items with speaker attribution and timestamps.
- **Executive Meeting Synthesis:** Combines chunk-level summaries into a structured, executive summary covering Overview, Discussion Points, Decisions, Action Items, Open Questions, and Final Outcomes.
- **Multi-Tenant Authentication & RBAC:** Organization-scoped multi-tenancy with secure `HttpOnly` session cookies and role-based permissions (`owner`, `admin`, `member`, `viewer`).
- **Cross-Platform Desktop & Web Client:** Desktop interface built with [Wails v2](https://wails.io/) and React/Vite, featuring synchronized audio playback, transcript search, speaker renaming, and task completion.

---

## Requirements

- **Operating System:** Ubuntu / Linux (WSL2 supported) or Windows 10/11 (x64)
- **Go:** 1.24+ (Go 1.26 recommended)
- **PostgreSQL:** Version 15+ with the `pgvector` extension installed
- **FFmpeg:** Installed and reachable in system `PATH` (`ffmpeg -version`)
- **Python:** Python 3.10+ with `soundfile` (and optionally `torch` + `pyannote.audio` for neural diarization)
- **Local AI (Default):** [Ollama](https://ollama.com/) with `llama3.1` and `all-minilm` models
- **Cloud AI (Optional):** Google Gemini API key ([Google AI Studio](https://aistudio.google.com/))
- **Node.js 18+ & Wails CLI (Optional):** For desktop client development (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`)

---

## Quick Start Setup

### 1. Clone Repository and Submodules

Clone the repository recursively to fetch `whisper.cpp`:

```bash
git clone --recurse-submodules <repository-url>
cd AI-meeting-note-taker
```

If already cloned without submodules:

```bash
git submodule update --init --recursive
```

---

### 2. Configure Environment Variables

Copy the example configuration file:

```bash
cp .env.example .env
# On Windows PowerShell:
# copy .env.example .env
```

Edit `.env` to configure your database and chosen LLM provider:

```dotenv
# Server
SERVER_PORT=8080
SERVER_ENV=development

# Database (PostgreSQL + pgvector)
DB_HOST=localhost
DB_PORT=5432
DB_NAME=meeting_notes
DB_USER=postgres
DB_PASSWORD=
DB_SSL_MODE=disable

# Background job broker (required for transcription)
REDIS_HOST=localhost
REDIS_PORT=6379
REDIS_PASSWORD=

# LLM Provider ("ollama" or "gemini")
LLM_PROVIDER=ollama

# Ollama Settings (Default Local Provider)
OLLAMA_BASE_URL=http://localhost:11434
OLLAMA_MODEL=llama3.1
OLLAMA_EMBED_MODEL=all-minilm

# Gemini Settings (Optional Cloud Provider)
GEMINI_API_KEY=
GEMINI_MODEL=gemini-2.5-pro

# Speech Transcription
TRANSCRIPTION_PROVIDER=whisper
WHISPER_MODEL=base
WHISPER_CLI_PATH=
WHISPER_MODEL_PATH=

# Diarization (Optional Hugging Face Token)
HF_TOKEN=
```

---

### 3. Database Setup (PostgreSQL + pgvector)

Ensure PostgreSQL has the `vector` extension installed, create the `meeting_notes` database, and apply migrations:

#### Ubuntu / WSL:
```bash
# Install PostgreSQL and pgvector package
sudo apt-get update
sudo apt-get install -y postgresql postgresql-18-pgvector

# Create database and activate vector extension
sudo -u postgres psql -c "CREATE DATABASE meeting_notes;"
sudo -u postgres psql -d meeting_notes -c "CREATE EXTENSION IF NOT EXISTS vector;"

# Run migrations
for f in $(ls -v internal/db/migrations/*.up.sql); do
  psql -h localhost -U postgres -d meeting_notes -f "$f"
done
```

---

### 4. Start Redis (Asynq Job Queue)

The backend requires Redis for its background transcription workers. On Ubuntu
or WSL, install and start Redis, then check that it responds:

```bash
sudo apt-get install -y redis-server
sudo service redis-server start
redis-cli ping
# PONG
```

For Docker Compose, start the `redis` service with `docker compose up -d redis`.
The default backend settings are `REDIS_HOST=localhost` and `REDIS_PORT=6379`;
set these in `.env` if Redis listens elsewhere. The current Asynq setup uses
Redis database 0.

---

### 5. Setup Ollama (Local AI Models)

Install [Ollama](https://ollama.com/) and pull the models used for summarization and vector embeddings:

```bash
# Pull chat/summarization model
ollama pull llama3.1

# Pull 384-dimensional embedding model (matches PostgreSQL vector schema)
ollama pull all-minilm
```

> **Note for WSL Users:** If Ollama is running on the Windows host while the Go backend runs in WSL, either set `OLLAMA_HOST=0.0.0.0:11434` in Windows, run the provided TCP bridge (`python proxy.py`), or set `OLLAMA_BASE_URL` to your Windows host IP in `.env`.

---

### 6. Build Whisper.cpp (Local Speech-to-Text)

Compile the `whisper-cli` binary and download the model:

#### Linux / Ubuntu / WSL:
```bash
cd whisper/whisper.cpp
cmake -B build
cmake --build build --target whisper-cli -j 4
bash ./models/download-ggml-model.sh base
cd ../..
```

#### Windows:
```powershell
cd whisper\whisper.cpp
cmake -B build
cmake --build build --config Release
.\models\download-ggml-model.cmd base
cd ..\..
```

The application automatically locates the binary at `whisper/whisper.cpp/build/bin/whisper-cli` (or `Release/whisper-cli.exe` on Windows).

*(Alternative: You can also use Python-based transcription via `pip install faster-whisper`; the system will automatically fall back to [`python/transcribe.py`](python/transcribe.py)).*

---

## Running the Application

### 1. Start the Backend Service

Always run from the project root directory:

```bash
go run ./cmd
```

On startup, the backend automatically:
1. Connects to PostgreSQL and verifies the connection pool.
2. Initializes the configured LLM provider (**Ollama** or **Gemini**).
3. Pings Redis and starts the Asynq workers. Startup fails if Redis is unavailable.
4. Starts the Gin HTTP server on `http://localhost:8080`.

Verify server health:

```bash
curl http://localhost:8080/health
# Returns: {"status":"ok"}
```

---

### 2. Run the Desktop Client (Wails / React)

In a separate terminal:

```bash
cd desktop/client
wails dev
```

Alternatively, run the web frontend in standalone Vite dev mode:

```bash
cd desktop/client/frontend
npm install
npm run dev
```

The Vite dev server will run on `http://localhost:5173`.

### Audio transcription jobs

Uploaded recordings are split into five-minute WAV chunks by default. Meet,
Teams, and Zoom recordings enqueue each completed chunk while capture continues.
The worker transcribes each chunk and saves a `.transcript.json` file and a
`.done` marker beside the WAV. When recording finishes, a finalization job
combines the chunk transcripts, runs speaker diarization, and creates the
meeting analysis.

`AUDIO_CHUNK_DURATION_SECONDS` changes the chunk length (30–3600 seconds;
default 300). The backend runs two separate single-slot Asynq workers. The
`live` worker handles newly captured chunks; the `default` worker handles
startup recovery, finalization, and legacy meeting jobs. This reserves a worker
slot for live chunks, though heavy recovery or diarization can still compete for
CPU and memory.

On startup, the backend scans `audio/live_chunks` and re-enqueues chunks that
have a `.ready.json` manifest but no `.done` marker, plus unfinished meeting
finalizers. Recovery and finalization use the separate `default` worker, so
they cannot occupy the live worker slot. They can still compete for CPU and
memory. Archived chunk folders outside `audio/live_chunks` are not scanned.

---

## Switching AI Providers

Switching between local and cloud AI is controlled entirely via `.env`:

### Run with Local Models (Ollama)
```dotenv
LLM_PROVIDER=ollama
OLLAMA_BASE_URL=http://localhost:11434
OLLAMA_MODEL=llama3.1
OLLAMA_EMBED_MODEL=all-minilm
```

### Run with Google Gemini Cloud
```dotenv
LLM_PROVIDER=gemini
GEMINI_API_KEY=your_gemini_api_key_here
GEMINI_MODEL=gemini-2.5-pro
```

Restart the server after updating `.env`.

---

## REST API Overview

Protected routes require an active session cookie obtained via `/api/v1/auth/login`.

### Authentication (`/api/v1/auth`)
- `POST /api/v1/auth/setup`: Create the initial organization and owner account.
- `POST /api/v1/auth/login`: Authenticate and receive `session` cookie.
- `POST /api/v1/auth/logout`: Invalidate session and clear cookie.
- `GET /api/v1/auth/me`: Current authenticated user information.
- `POST /api/v1/auth/invitations`: Invite new members (`owner`/`admin` only).
- `POST /api/v1/auth/invitations/accept`: Accept invitation token and set account password.
- `GET /api/v1/auth/organization/members`: List organization team members.
- `PATCH /api/v1/auth/users/:id/role`: Change user role (`admin`, `member`).

### Recordings & Processing (`/api/v1/recordings`)
- `POST /api/v1/recordings`: Upload audio/video recording (multipart field: `recording`). Executes audio extraction, Whisper STT, diarization, chunk embeddings, and LLM summarization.
- `POST /api/v1/recordings/meet`: Join and record a Google Meet, then queue the audio for the same transcription and AI-processing workflow. JSON body: `{"meet_url":"https://meet.google.com/abc-defg-hij","bot_name":"Afterword","max_minutes":30}`. The meeting URL is supplied per request. `bot_name` defaults to `Techyz Notetaker`; `max_minutes` defaults to `120` and is capped at `1440`. The endpoint returns after capture with the meeting and processing job IDs.
- `POST /api/v1/recordings/teams`: Join and record a Microsoft Teams meeting, then queue the audio for the same transcription and AI-processing workflow. JSON body: `{"teams_url":"https://teams.microsoft.com/l/meetup-join/...","bot_name":"Afterword","max_minutes":30}`. The URL must be an HTTPS Teams meeting link on `teams.microsoft.com` or `teams.live.com`. `bot_name` defaults to `Techyz Notetaker`; `max_minutes` defaults to `120` and is capped at `1440`.
- `POST /api/v1/recordings/zoom`: Join and record a Zoom meeting, then queue the audio for the same transcription and AI-processing workflow. JSON body: `{"zoom_url":"https://zoom.us/j/123456789","bot_name":"Afterword","max_minutes":30}`. HTTPS meeting links on `zoom.us`/`zoom.com` and their subdomains are supported. `bot_name` defaults to `Techyz Notetaker`; `max_minutes` defaults to `120` and is capped at `1440`.
- `POST /api/v1/recordings/:id/generate-ai-results`: Re-trigger AI analysis, chunk embeddings, decisions, and action item generation on an existing meeting.

The meeting recorder attaches to Chrome's remote debugging endpoint at `http://127.0.0.1:9222` by default. Set `MEETBOT_ATTACH_URL` to override it. The backend must be able to reach that Chrome instance, and the meeting bot source must be available under the repository root; set `MEETBOT_DIR` if the backend is started from another working directory.

### Meetings & Outcomes (`/api/v1/meetings`)
- `GET /api/v1/meetings`: List all meetings for the current user's organization.
- `GET /api/v1/meetings/:id`: Get meeting details and summary.
- `GET /api/v1/meetings/:id/audio`: Stream meeting audio.
- `PUT /api/v1/meetings/:id`: Update meeting details.
- `DELETE /api/v1/meetings/:id`: Delete meeting and cascaded data.
- `GET /api/v1/meetings/:id/decisions`: List decisions extracted from the meeting.
- `GET /api/v1/meetings/:id/action-items`: List action items for the meeting.
- `PATCH /api/v1/action-items/:id/complete`: Mark an action item as completed.

### Transcripts (`/api/v1/meetings/:id/transcript-segments`)
- `GET /api/v1/meetings/:id/transcript-segments`: List timestamped speaker segments.
- `PUT /api/v1/meetings/:id/transcript-segments/update-speakers`: Batch rename speaker labels (e.g., replace `SPEAKER_00` with `Alice`).
- `PUT /api/v1/transcript-segments/:id`: Update a transcript segment's text.
- `DELETE /api/v1/transcript-segments/:id`: Delete a transcript segment.

---

## Project Structure

```text
cmd/                     # Go application entrypoint (main.go)
internal/
  auth/                  # Password hashing & token utilities
  config/                # Environment loader & system configuration
  db/                    # PostgreSQL pool, SQL migrations, sqlc queries
  diarization/           # Python pyannote.audio runner with fallback
  handlers/              # HTTP request handlers (Auth, Meeting, Recording, Transcript)
  inference/             # Whisper runtime telemetry (CPU, RAM, RTF via gopsutil)
  llm/                   # Unified LLM & embedding abstraction (Ollama & Gemini)
  middleware/            # Session auth & role-based access control
  repository/            # Repository pattern wrapping sqlc queries
  router/                # Gin router setup and CORS configuration
  services/              # Core business services (Audio, File, Transcribe, DB services)
  transcription/         # Speech-to-text runner & cloud fallback
desktop/
  client/                # Wails v2 desktop application & React/Vite frontend
python/
  diarize.py             # Neural speaker diarization script (pyannote.audio)
  transcribe.py          # Faster-Whisper / OpenAI Whisper fallback script
whisper/whisper.cpp/     # Whisper C++ submodule & local models
audio/                   # Normalized WAVs and live_chunks/<meeting-id> chunk state
recordings/              # Incoming uploaded media storage (transient)
transcripts/             # Merged transcript segment cache
summaries/               # Meeting analysis and summary JSON outputs
architecture.md          # Comprehensive architecture and technical documentation
.env.example             # Documented environment variable template
```

---

## Troubleshooting

- **Redis connection error / background worker unavailable:** Start Redis and verify `redis-cli ping` returns `PONG`. The backend will not start its HTTP service without Redis.
- **A chunk is not being processed:** Check the backend console for `[Audio Chunk] picked up` and `[Whisper] resolved`. The first confirms the live worker received the task; the second reports whether it selected `whisper-cli` or the Python fallback. Check that the chunk has a `.ready.json` manifest and no `.done` marker. The reserved live worker prevents recovery/finalization jobs from occupying its queue slot, but CPU-heavy diarization can still slow Whisper.
- **Whisper executable not found:** Build `whisper.cpp` using CMake or set `WHISPER_CLI_PATH` in `.env`. Python transcription is used only if the CLI or selected GGML model is unavailable.
- **Whisper model not found:** Ensure `ggml-base.bin` exists in `whisper/whisper.cpp/` or `whisper/whisper.cpp/models/`, or set `WHISPER_MODEL_PATH` in `.env`.
- **Ollama connection refused:** Ensure the Ollama daemon is running (`ollama serve` or Ollama desktop app) and that models `llama3.1` and `all-minilm` are pulled (`ollama list`).
- **Database connection error:** Ensure PostgreSQL is running, the database exists (`meeting_notes`), and the `vector` extension is enabled (`CREATE EXTENSION IF NOT EXISTS vector;`).
- **FFmpeg extraction failed:** Verify `ffmpeg` is installed and reachable via `ffmpeg -version`.
- **Diarization warnings:** If `HF_TOKEN` is not set or unauthorized for `pyannote/speaker-diarization-3.1`, the system gracefully assigns segments to `SPEAKER_00` without failing the pipeline.

### Reset the transcription queue

To discard queued and active transcription work without deleting the saved WAVs:

1. Stop the backend. Stop only its `python/diarize.py`, `python/transcribe.py`,
   and `whisper-cli` child processes; avoid ending unrelated Python processes.
2. In Ubuntu/WSL, delete only this app's Asynq keys from Redis database 0:

   ```bash
   for q in default live; do
     redis-cli --scan --pattern "asynq:{${q}}:*" | xargs -r redis-cli DEL
   done
   ```

3. Move the pending chunk folder outside the recovery scan so startup does not
   enqueue the old manifests again. Run this in PowerShell from the repository
   root; it preserves the chunk files in a timestamped archive:

   ```powershell
   $archive = "audio\live_chunks_archive_$(Get-Date -Format yyyyMMdd_HHmmss)"
   Move-Item -LiteralPath "audio\live_chunks" -Destination $archive
   New-Item -ItemType Directory -Path "audio\live_chunks" | Out-Null
   ```

4. Start the backend again. Archived chunks are preserved but will not be
   transcribed automatically. Restore a meeting directory to `audio/live_chunks`
   if you want startup recovery to process it later.
