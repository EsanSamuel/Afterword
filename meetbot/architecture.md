# Google Meet Bot Architecture

This document describes the Google Meet capture flow, from the frontend provider
modal through browser automation and into the shared meeting-processing pipeline.
For the rest of the application architecture, see the repository
[architecture document](../architecture.md).

## Scope and current support

Google Meet is the only meeting-platform bot currently implemented. The frontend
offers Google Meet as an available provider and Microsoft Teams as "Coming soon";
there is no Teams capture service or endpoint yet.

The bot joins a Meet call as a named participant, posts a best-effort recording
notice in the call chat, records incoming participant audio, and passes the
resulting WAV to the existing transcription and summarization pipeline.

## Components

```mermaid
flowchart LR
    User --> UI["React frontend<br/>Join with bot modal"]
    UI -->|"POST /api/v1/recordings/meet"| Gin["Authenticated Gin route"]
    Gin --> Handler["RecordingHandler.MeetingBotRecording"]
    Handler --> MeetService["GoogleMeetBotService"]
    MeetService --> Browser["Chrome or Edge<br/>remote debugging :9222"]
    MeetService --> CLI["meetbot/cmd/record"]
    CLI --> Meet["Google Meet"]
    CLI --> WebM["Temporary WebM audio"]
    CLI --> FFmpeg["ffmpeg"]
    FFmpeg --> WAV["Meet capture WAV"]
    Handler --> AudioService["AudioService"]
    AudioService --> Normalized["audio/<uuid>.wav<br/>mono, 16 kHz"]
    Handler --> DB["PostgreSQL meeting record"]
    Handler --> Queue["Asynq / Redis"]
    Queue --> Job["Meeting processing job"]
    Job --> Results["Transcript, diarization,<br/>decisions, action items, summary"]
    Results --> DB
```

## Capture request lifecycle

1. The user opens **Join with bot**, chooses Google Meet, enters a meeting URL,
   and submits it. The modal remains open while the request is capturing the
   meeting. Microsoft Teams is displayed as unavailable.
2. The frontend sends an authenticated JSON request:

   ```http
   POST /api/v1/recordings/meet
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
   `max_minutes` defaults to 10 and must be between 1 and 1440.
3. The handler validates the URL, reads the authenticated user's organization,
   locates the repository (or uses `MEETBOT_DIR`), and prepares a uniquely named
   temporary WAV path under `RECORDINGS_DIR` (default `recordings/`).
4. `GoogleMeetBotService` locates and starts Chrome or Edge with remote
   debugging enabled on port 9222, then runs `meetbot/cmd/record` with the
   validated link, bot name, output path, and time limit. The recorder attaches
   to that browser using Chrome DevTools Protocol through `chromedp`.
5. The handler standardizes the captured audio through `AudioService` and
   FFmpeg. The normalized audio is mono, 16 kHz WAV stored at
   `audio/<uuid>.wav`. The temporary capture WAV and WebM are removed when the
   request finishes.
6. The handler creates a meeting row scoped to the user's organization and
   enqueues a `meeting:process` Asynq job. It returns `202 Accepted` with the
   meeting ID and job ID after capture and enqueueing finish.
7. The existing worker transcribes the WAV, runs speaker diarization, stores
   transcript segments, extracts decisions and action items, creates the final
   summary, and updates the meeting processing status. The frontend checks
   progress and refreshes the meeting when processing completes.

The HTTP request remains open for the duration of the capture, which ends when
the call ends, the bot is removed, the time limit is reached, or the request is
cancelled. The asynchronous processing phase begins only after capture succeeds.

## Recorder internals

`meetbot/cmd/record` installs an initialization script into each new page before
Meet loads. That script wraps `RTCPeerConnection`, collects incoming audio
tracks, mixes them through the Web Audio API, and records the mixed stream with
`MediaRecorder`. Audio chunks are transferred to the Go process through a
Chrome runtime binding and written to a temporary WebM file.

The recorder then:

1. Opens the supplied Meet URL and checks for known blocked/ended states.
2. Enters the configured guest name when Meet shows a name field.
3. Attempts to disable the bot's microphone and camera, then clicks **Join now**
   or **Ask to join**.
4. Waits for admission. The lobby wait has a fixed 10-minute timeout.
5. Starts recording after confirming the bot is in the meeting and attempts to
   post a notice in chat that the meeting is being recorded and transcribed.
6. Stops on meeting exit/removal, the `-max` recording cap, or an interrupt
   signal. It flushes the final audio chunks and leaves the call.
7. Converts WebM to mono 16 kHz WAV using the `ffmpeg` executable on `PATH`.

Screenshots and diagnostics are written to the recorder's `debug/` directory.
The chat notice is best-effort because Google Meet's UI selectors may change.

## Service and configuration

The backend initializes `GoogleMeetBotService` in `cmd/main.go` and injects it
into `RecordingHandler`. The service owns URL validation, Meet-code extraction,
repository discovery, browser startup, and invocation of the recorder process.
The HTTP handler coordinates organization scoping, files, meeting persistence,
and processing-job enqueueing.

| Setting | Default | Purpose |
| --- | --- | --- |
| `MEETBOT_DIR` | Search upward from the backend working directory | Repository root containing `meetbot/cmd/record` |
| `RECORDINGS_DIR` | `<repository-root>/recordings` | Temporary capture WAV location |
| `MEETBOT_ATTACH_URL` | `http://127.0.0.1:9222` | DevTools endpoint passed to the recorder |
| `MEETBOT_EXECUTABLE` | `go` | Executable used instead of `go run` for the recorder |
| `WHISPER_MODEL_PATH` | Empty | Model path included in the queued processing job |

The current service locates Chrome or Edge by checking standard Windows install
locations, then starts the browser with `--remote-debugging-port=9222`,
`--user-data-dir=C:\meetbot-profile`, and `--mute-audio`. The service currently
does not configure those browser paths, profile, or port through environment
variables. `MEETBOT_ATTACH_URL` should therefore point at the browser endpoint
started on port 9222 when using the backend-managed launch flow.

Requirements for capture:

- Chrome or Microsoft Edge installed in one of the service's known Windows
  locations.
- `ffmpeg` on `PATH`.
- Go on `PATH` unless `MEETBOT_EXECUTABLE` is set.
- Backend access to the repository bot source and the configured browser
  debugging endpoint.
- The meeting host must admit the bot if the meeting requires approval.

## Errors and operational behavior

The endpoint returns a client error for malformed requests, invalid Meet links,
or out-of-range recording limits. It returns an error if browser discovery or
startup fails, the recorder exits unsuccessfully, no WAV is produced, audio
normalization fails, the meeting cannot be saved, or the processing job cannot
be queued. On enqueue failure, it marks the created meeting `FAILED`.

Capture failures are returned to the caller; successful requests return a
`QUEUED` meeting response once the capture is complete. The job's progress can
then be read from the existing meeting progress endpoint.

## Direct CLI use

From the repository root, the recorder can be started independently:

```powershell
go run ./meetbot/cmd/record `
  -attach http://127.0.0.1:9222 `
  -out meeting.wav `
  -max 10 `
  "https://meet.google.com/abc-defg-hij" `
  "Techyz Notetaker"
```

The direct CLI also supports launching its own browser when `-attach` is
omitted. The backend integration uses attach mode after starting Chrome or Edge.
