# Meeting Bot Architecture

This document describes the meeting bot capture flow, from the frontend provider
modal through browser automation and into the shared meeting-processing pipeline.
For the rest of the application architecture, see the repository
[architecture document](../architecture.md).

## Scope and current support

Google Meet, Microsoft Teams, and Zoom are supported through platform-specific
browser adapters in the shared recorder.

The bot joins a meeting as a named participant, posts a best-effort recording
notice in the call chat, records incoming participant audio, and passes the
resulting WAV to the existing transcription and summarization pipeline.

## Components

```mermaid
flowchart LR
    User --> UI["React frontend<br/>Join with bot modal"]
    UI -->|"POST /api/v1/recordings/{meet,teams,zoom}"| Gin["Authenticated Gin route"]
    Gin --> Handler["RecordingHandler platform handler"]
    Handler --> MeetService["Meeting bot service"]
    MeetService --> Browser["Chrome or Edge<br/>remote debugging :9222"]
    MeetService --> CLI["meetbot/cmd/record"]
    CLI --> Meet["Google Meet / Teams / Zoom"]
    CLI --> WebM["Temporary WebM audio"]
    CLI --> FFmpeg["ffmpeg"]
    FFmpeg --> WAV["Captured meeting WAV"]
    Handler --> AudioService["AudioService"]
    AudioService --> Normalized["audio/<uuid>.wav<br/>mono, 16 kHz"]
    Handler --> DB["PostgreSQL meeting record"]
    Handler --> Queue["Asynq / Redis"]
    Queue --> Job["Meeting processing job"]
    Job --> Results["Transcript, diarization,<br/>decisions, action items, summary"]
    Results --> DB
```

## Capture request lifecycle

1. The user opens **Join with bot**, chooses Google Meet, Microsoft Teams, or
   Zoom, enters a meeting URL, and submits it. The modal remains open while the
   request is capturing the meeting.
2. The frontend sends an authenticated JSON request:

   ```http
   POST /api/v1/recordings/{meet,teams,zoom}
   Content-Type: application/json
   Cookie: session=...
   ```

   ```json
   {
     "meet_url": "https://meet.google.com/abc-defg-hij",
     "bot_name": "Afterword",
     "max_minutes": 30
   }
   ```

   `meet_url` is required. `bot_name` defaults to `Techyz Notetaker`.
   `max_minutes` defaults to 120 and must be between 1 and 1440.
   Microsoft Teams requests use `/recordings/teams` and `teams_url`; Zoom
   requests use `/recordings/zoom` and `zoom_url`. Zoom accepts HTTPS meeting
   links on `zoom.us` or `zoom.com` and their subdomains, and normalizes them
   to the direct `app.zoom.us` web-client URL so the recorder can inspect the
   meeting page rather than Zoom's outer iframe.
3. The handler validates the URL, reads the authenticated user's organization,
   locates the repository (or uses `MEETBOT_DIR`), and prepares a uniquely named
   temporary WAV path under `RECORDINGS_DIR` (default `recordings/`).
4. The platform bot service locates and starts Chrome or Edge with remote
   debugging enabled on port 9222, then runs `meetbot/cmd/record` with the
   validated link, bot name, output path, and time limit. The recorder detects
   the platform from the URL and attaches to that browser using Chrome DevTools
   Protocol through `chromedp`.
5. The bot writes capture audio while the meeting is in progress. The handler
   normalizes the audio to mono, 16 kHz WAV and writes each completed chunk
   under `audio/live_chunks/<meeting-id>/` with a `.ready.json` manifest.
6. A watcher enqueues each ready chunk as a `meeting:audio-chunk` Asynq task on
   the dedicated `live` worker. Whisper runs during the meeting; successful
   chunks receive `.transcript.json` and `.done` files and transcript segments
   are persisted incrementally.
7. When capture ends, the handler writes `finalize.json` and queues
   `meeting:finalize-incremental-audio`. The worker waits for all chunk `.done`
   markers, combines transcripts, runs diarization, and creates the meeting
   analysis. The endpoint returns `202 Accepted` after capture and queueing;
   the frontend checks progress until finalization completes.

The HTTP request remains open for the duration of capture, which ends when the
call ends, the bot is removed, the time limit is reached, or the request is
cancelled. Chunk transcription runs concurrently with capture; final speaker
assignment and meeting analysis begin after capture and all chunks finish.

## Recorder internals

`meetbot/cmd/record` installs an initialization script into each new page before
the meeting client loads. That script wraps `RTCPeerConnection`, collects incoming audio
tracks, mixes them through the Web Audio API, and records the mixed stream with
`MediaRecorder`. Audio is passed to the Go process, converted into WAV chunks,
and made available to the Asynq watcher as each chunk is finalized.

The recorder then:

1. Opens the supplied meeting URL and checks for known blocked/ended states.
2. Selects the web client when prompted and enters the configured guest name
   when the platform shows a name field.
3. Attempts to disable the bot's microphone and camera, then joins the call.
4. Waits for admission. The lobby wait has a fixed 10-minute timeout.
5. Starts recording after confirming the bot is in the meeting and attempts to
   post a notice in chat that the meeting is being recorded and transcribed.
6. Stops on meeting exit/removal, the `-max` recording cap, or an interrupt
   signal. It flushes the final audio chunk and leaves the call.
7. Converts captured audio to mono 16 kHz WAV using the `ffmpeg` executable on
   `PATH`; ready chunks are queued as they are written.

Screenshots and diagnostics are written to the recorder's `debug/` directory.
The chat notice is best-effort because meeting platform UI selectors may change.

## Service and configuration

The backend initializes the platform bot services in `cmd/main.go` and injects
them into `RecordingHandler`. Each service owns URL validation and meeting ID
extraction where applicable, repository discovery, browser startup, and
invocation of the recorder process.
The HTTP handler coordinates organization scoping, files, meeting persistence,
and processing-job enqueueing.

| Setting | Default | Purpose |
| --- | --- | --- |
| `MEETBOT_DIR` | Search upward from the backend working directory | Repository root containing `meetbot/cmd/record` |
| `RECORDINGS_DIR` | `<repository-root>/recordings` | Temporary capture WAV location |
| `MEETBOT_ATTACH_URL` | `http://127.0.0.1:9222` | DevTools endpoint passed to the recorder |
| `MEETBOT_EXECUTABLE` | `go` | Executable used instead of `go run` for the recorder |
| `WHISPER_MODEL_PATH` | Empty | Model path included in the queued processing job |
| `AUDIO_CHUNK_DURATION_SECONDS` | `300` | Live chunk duration in seconds (accepted range 30–3600) |
| `REDIS_HOST` | `localhost` | Redis host used by the Asynq worker |
| `REDIS_PORT` | `6379` | Redis port used by the Asynq worker |

The services locate Chrome or Edge by checking standard Windows install
locations, then start the browser with `--remote-debugging-port=9222`, a fresh
temporary browser profile, and `--mute-audio`. `MEETBOT_ATTACH_URL` should point
at the browser endpoint started on port 9222 when using the backend-managed
launch flow.

Requirements for capture:

- Chrome or Microsoft Edge installed in one of the service's known Windows
  locations.
- `ffmpeg` on `PATH`.
- Go on `PATH` unless `MEETBOT_EXECUTABLE` is set.
- Backend access to the repository bot source and the configured browser
  debugging endpoint.
- The meeting host must admit the bot if the meeting requires approval.

## Errors and operational behavior

The endpoints return a client error for malformed requests, invalid meeting links,
or out-of-range recording limits. They return an error if browser discovery or
startup fails, the recorder exits unsuccessfully, no WAV is produced, audio
normalization fails, the meeting cannot be saved, or the processing job cannot
be queued. On enqueue failure, it marks the created meeting `FAILED`.

Redis is required before the backend starts. Startup pings Redis and exits with
an explicit error if the connection fails. The backend runs separate one-slot
Asynq servers: the live server handles new chunks, while the background server
handles recovery, finalization, and legacy meeting jobs. This keeps background
jobs from taking the live worker slot, but CPU and memory are still shared. On
restart, unfinished `.ready.json` manifests under `audio/live_chunks` are
re-enqueued on the background server; see the queue reset instructions in the
main `README.md` before clearing Redis.

Capture failures are returned to the caller; successful requests return a
`PROCESSING` response once capture and queueing complete. The job's progress can
then be read from the existing meeting progress endpoint.

## Direct CLI use

From the repository root, the recorder can be started independently:

```powershell
go run ./meetbot/cmd/record `
  -attach http://127.0.0.1:9222 `
  -out meeting.wav `
  -max 120 `
  "https://meet.google.com/abc-defg-hij" `
  "Techyz Notetaker"
```

The direct CLI also supports launching its own browser when `-attach` is
omitted. The backend integration uses attach mode after starting Chrome or Edge.
