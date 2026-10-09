# Engineering Specification & Implementation Plan
## Autonomous Meeting Bot & Named Participant Identification Engine

**Document Version:** 2.0  
**Target Architecture:** On-Premise / Enterprise Privacy-First  
**Target Platforms:** Google Meet, Microsoft Teams, Zoom  
**Date:** October 2026  

---

## 1. Executive Summary & Baseline Architecture

### 1.1. Context & Recent Milestones
The platform has established a reliable, asynchronous pipeline foundation:
- **Asynchronous Execution:** Redis and `hibiken/asynq` decouple media upload from heavy AI inference, eliminating HTTP 504 gateway timeouts.
- **Resilient Pipeline:** Vector embedding generation is decoupled from transcript chunking, Ollama HTTP client timeouts are strictly enforced with 180s chunk durations, and worker panic/cancellation recovery prevents stuck job states.
- **Containerization:** `docker-compose.yml` unifies PostgreSQL (`pgvector`), Redis, and the Go backend.

### 1.2. The Next Core Challenges
1. **Manual Screen Capture vs. Autonomous Bot:** The application currently requires a human user to start recording, select a browser tab via `getDisplayMedia`, and remember to enable "Share audio". If the user mutes their tab, changes tabs, or disconnects, the recording breaks.
2. **Anonymous Speakers (`Speaker 00`, `Speaker 1`):** Capture receives a **single composite mono/stereo audio mix**. Acoustic clustering (Pyannote) groups similar vocal tracts together, but cannot map clusters to real human names without platform signals or voiceprints.

---

## 2. Target Architecture Overview

```mermaid
flowchart TD
    subgraph Ingress ["1. Meeting Trigger & Scheduling"]
        Calendar["Calendar Ingestion<br/>(Google Calendar / MS 365)"]
        AdHoc["Manual Ingress<br/>(Paste Meet/Teams/Zoom URL)"]
    end

    subgraph BotOrchestrator ["2. Meeting Bot Microservice (meeting-bot)"]
        Manager["Bot Manager (Go API Gateway)"]
        Headless["Headless Chromium Container<br/>(Puppeteer / Playwright + PulseAudio)"]
        DomWatcher["DOM & Active-Speaker Observer<br/>(Roster Names + Avatar Border Events)"]
        AudioSink["Virtual Audio Sink (snd-aloop / ALSA)<br/>(Raw 16kHz PCM Stream)"]
    end

    subgraph WorkerPipeline ["3. Processing & Identity Resolution (Asynq Workers)"]
        Whisper["Faster-Whisper / whisper.cpp<br/>(Timestamped Audio Transcription)"]
        Diarize["Pyannote Diarization<br/>(Acoustic Turn Boundaries)"]
        IdentityEngine["Identity Resolution Engine<br/>• DOM Event Alignment<br/>• Voiceprint Matching (pgvector)<br/>• Calendar RSVP Correlation"]
        SecretaryAI["Secretary AI (Ollama / Llama 3.1)<br/>• Attendees & Apologies<br/>• Formal Minutes & Action Items"]
    end

    subgraph Storage ["4. Persistence & Output"]
        DB[(PostgreSQL 18 + pgvector)]
        UI["Web / Desktop Dashboard"]
    end

    Calendar --> Manager
    AdHoc --> Manager
    Manager --> Headless
    Headless --> DomWatcher
    Headless --> AudioSink
    DomWatcher -- "JSON Events: {timestamp, speaker_name}" --> Manager
    AudioSink -- "Audio Stream" --> Manager
    Manager --> DB
    Manager --> Whisper
    Manager --> Diarize
    Whisper --> IdentityEngine
    Diarize --> IdentityEngine
    DomWatcher --> IdentityEngine
    IdentityEngine --> SecretaryAI
    SecretaryAI --> DB
    DB --> UI
```

---

## 3. Pillar 1: Autonomous Meeting Bot (Platform Ingress)

Instead of relying on browser screen-sharing audio, a dedicated **headless bot container** joins the call as a legitimate participant, captures audio at the system level, tracks who is speaking via the meeting UI, and posts recordings to the backend.

### 3.1. Architectural Selection: Headless Chromium vs. Cloud APIs

| Feature | Option A: Native Cloud APIs (Zoom/Teams SDK) | Option B: Headless Chromium Bot (Selected) |
| :--- | :--- | :--- |
| **Google Meet Support** | ❌ No direct server-side audio capture API | ✅ Works natively via browser DOM |
| **Privacy / On-Premise** | ⚠️ Requires enterprise tenant app approvals | ✅ 100% self-hosted inside customer perimeter |
| **Cost** | High (per-minute vendor fees, e.g. Recall.ai) | Zero marginal cost; runs in Docker |
| **Active Speaker Signals** | Metadata events via platform webhook | Intercepts DOM highlighting & WebRTC stats |
| **Maintenance** | Medium (API versioning) | Medium (DOM selector monitoring) |

### 3.2. Bot Container Design (`meeting-bot`)

```mermaid
sequenceDiagram
    autonumber
    actor User as User / Calendar
    participant GoAPI as Go Core API
    participant Bot as Bot Microservice (Chromium)
    participant Meet as Google Meet / Teams / Zoom
    participant Worker as Asynq Worker Pipeline

    User->>GoAPI: POST /api/v1/meetings/join { url, platform }
    GoAPI->>Bot: Spawn Bot Session (Target URL)
    Bot->>Meet: Join Call (Name: "AI Note Taker")
    Note over Bot,Meet: Bypasses audio/video permissions; virtual mic muted
    Meet-->>Bot: Admitted to Room
    
    loop During Meeting
        Bot->>Bot: Capture mixed tab audio to PulseAudio sink
        Meet->>Bot: Speaker speaking (DOM active highlight)
        Bot->>GoAPI: Stream event { timestamp_ms: 12450, speaker_name: "John Doe" }
    end

    Meet-->>Bot: Call Ended / Host kicks / Last participant left
    Bot->>GoAPI: Finalize audio stream + speaker events JSON
    GoAPI->>Worker: Enqueue "meeting:process" with DOM Speaker Timeline
```

### 3.3. Platform Adapters

1. **Google Meet (`meet.google.com/*`):**
   - **Authentication:** Bot joins as guest with pre-configured display name (e.g., `Techyz AI Secretary`).
   - **DOM Selectors:**
     - Active speaker indicator: `div[data-visualcompletion="ignore-dynamic"][data-self-name]` and `div[data-requested-participant-id]`.
     - Participant roster: Inspects aria labels on avatar tiles (`div[data-participant-id]`).
   - **Leave Trigger:** Observes count of active call tiles; leaves when participant count drops to 1.
2. **Microsoft Teams (`teams.microsoft.com/*`):**
   - Joins via web client (`/v2/` web interface).
   - Detects active speaker via `.ui-chat__item` and `[data-tid="active-speaker-avatar"]`.
3. **Zoom (`zoom.us/wc/*`):**
   - Joins via Zoom Web Client (`/wc/join/{meeting-id}`).
   - Avoids native app downloads; reads attendee name list from `.speaker-bar` and canvas overlays.

---

## 4. Pillar 2: Named Participant Identification Engine

### 4.1. The Three-Layer Identification Matrix

Acoustic diarization alone produces generic labels (`SPEAKER_00`, `SPEAKER_01`). We resolve identities by stacking three independent confidence signals:

```mermaid
flowchart TD
    Cluster["Acoustic Cluster (Turn 04: 02:15 - 02:45)"]
    
    S1["Signal 1: DOM Active Speaker Stream<br/>Bot captured: 'John Doe' active from 02:14 to 02:46<br/><b>Confidence: 95%</b>"]
    S2["Signal 2: Voiceprint Cosine Similarity<br/>pgvector cosine distance to John Doe profile < 0.15<br/><b>Confidence: 90%</b>"]
    S3["Signal 3: Calendar & Transcript Context<br/>John Doe is on invitee list; Transcript: 'Hi, John here...'<br/><b>Confidence: 80%</b>"]

    Cluster --> S1 & S2 & S3
    S1 & S2 & S3 --> Arbiter["Resolution Arbiter<br/>Threshold >= 0.85"]
    Arbiter --> Result["Resolved Speaker:<br/><b>John Doe</b>"]
```

### 4.2. Strategy Details

#### Strategy A: Real-Time DOM Event Correlation (Deterministic)
When the bot is present in the call, it injects a lightweight `MutationObserver` script:
```javascript
// Injected into Chromium call page
const observer = new MutationObserver((mutations) => {
    // Detect speaking outline ring in Meet/Teams
    document.querySelectorAll('[data-participant-id]').forEach(tile => {
        if (tile.classList.contains('active-speaker-ring')) {
            window.emitSpeakerEvent({
                timestamp: Date.now(),
                name: tile.getAttribute('data-self-name') || tile.innerText.trim()
            });
        }
    });
});
```
The Go server aligns these intervals with Pyannote's acoustic turn boundaries using time-overlap intersection over union (IoU).

#### Strategy B: Persistent Acoustic Voiceprints (`pgvector`)
For recurring team members, the system remembers voices across meetings:
- Extract 512-dimensional d-vectors using Pyannote `Embedding` or SpeechBrain.
- When an identity is confirmed (via DOM match or user edit), calculate and persist the vector centroid.
- On subsequent meetings where DOM signals are absent (e.g. ad-hoc audio uploads), perform a fast HNSW cosine search:
  $$\text{Similarity}(u, v) = 1 - \frac{u \cdot v}{\|u\|_2 \|v\|_2} > 0.82$$

#### Strategy C: Calendar & LLM Conversational Inference
- Pull calendar attendees for the meeting slot.
- If Pyannote finds 3 distinct speakers and the calendar invite had 3 attendees (Alice, Bob, Charlie), constrain the candidate pool to those 3 individuals.
- Use Ollama to parse conversational disambiguation clues:
  - *"Thanks Bob, I'll take that over."* $\to$ Next speaker is likely not Bob.
  - *"This is Charlie from DevOps..."* $\to$ Maps current speaker cluster to Charlie.

---

## 5. Pillar 3: Secretary AI (Formal Meeting Minutes)

Recaps are insufficient for enterprise auditability. The Secretary AI extracts structured corporate minutes adhering to formal governance standards.

### 5.1. Target Corporate Schema

```json
{
  "meeting_minutes": {
    "title": "Weekly Infrastructure & Architecture Sync",
    "date": "2026-10-05T13:00:00Z",
    "duration_minutes": 42,
    "attendance": {
      "attendees": [
        { "name": "John Doe", "email": "johndoe@techyz.com", "role": "Host" },
        { "name": "Mary Johnson", "email": "mary@techyz.com", "role": "Participant" }
      ],
      "apologies": [
        { "name": "Sarah Connor", "email": "sarah@techyz.com", "reason": "Absent from call" }
      ]
    },
    "agenda_items": [
      {
        "topic": "Migration to Local LLM Infrastructure",
        "discussion_summary": "Evaluated Ollama vs Cloud APIs. Addressed data privacy and latency.",
        "key_contributions": [
          { "speaker": "Mary Johnson", "point": "Benchmarked Llama 3.1 8B on-premise; 42 tok/sec is sufficient." },
          { "speaker": "John Doe", "point": "Emphasized that enterprise clients require Zero Data Retention." }
        ],
        "decisions_made": [
          "Approved decommissioning external cloud API fallbacks for enterprise tier accounts."
        ]
      }
    ],
    "action_items": [
      {
        "task": "Deploy Ollama cluster to on-premise Kubernetes with vLLM backend",
        "assignee": "Mary Johnson",
        "deadline": "2026-10-19",
        "priority": "HIGH",
        "status": "OPEN"
      }
    ]
  }
}
```

---

## 6. Database Schema Migrations

### Migration `000008_meeting_bot_and_voiceprints.up.sql`

```sql
-- Bot session tracking
CREATE TABLE meeting_bots (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    meeting_id UUID NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    platform VARCHAR(50) NOT NULL, -- 'google_meet', 'ms_teams', 'zoom'
    meeting_url TEXT NOT NULL,
    bot_status VARCHAR(50) NOT NULL DEFAULT 'INITIALIZING', -- 'JOINING', 'RECORDING', 'LEFT', 'FAILED'
    joined_at TIMESTAMPTZ,
    left_at TIMESTAMPTZ,
    error_log TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_meeting_bots_meeting ON meeting_bots(meeting_id);

-- Raw DOM speaker timeline events captured by bot
CREATE TABLE bot_speaker_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    meeting_id UUID NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    speaker_name VARCHAR(255) NOT NULL,
    timestamp_ms BIGINT NOT NULL,
    confidence DOUBLE PRECISION DEFAULT 1.0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_bot_speaker_events_meeting ON bot_speaker_events(meeting_id, timestamp_ms);

-- Persistent voiceprint biometric profiles (pgvector)
CREATE TABLE speaker_profiles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    display_name VARCHAR(255) NOT NULL,
    email VARCHAR(255),
    voice_embedding vector(512) NOT NULL,
    samples_trained INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_speaker_profiles_vector ON speaker_profiles 
USING hnsw (voice_embedding vector_cosine_ops);

-- Formal meeting minutes relations
CREATE TABLE meeting_attendees (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    meeting_id UUID NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    email VARCHAR(255),
    is_present BOOLEAN NOT NULL DEFAULT TRUE,
    is_apology BOOLEAN NOT NULL DEFAULT FALSE,
    speaking_time_seconds DOUBLE PRECISION DEFAULT 0.0
);

CREATE INDEX idx_meeting_attendees ON meeting_attendees(meeting_id);
```

---

## 7. Phased Implementation Roadmap

```mermaid
gantt
    title Meeting Bot & Participant Identity Implementation
    dateFormat  YYYY-MM-DD
    section Sprint 1: Bot Foundation
    Dockerized Bot Container (Puppeteer/ALSA) :s1_1, 2026-10-06, 7d
    Go Bot Dispatcher & API Contracts         :s1_2, after s1_1, 5d
    section Sprint 2: Platform Adapters
    Google Meet Adapter & DOM Observer        :s2_1, after s1_2, 6d
    Microsoft Teams & Zoom Web Adapters       :s2_2, after s2_1, 8d
    section Sprint 3: Identity Engine
    DOM-to-Audio Turn Alignment Engine        :s3_1, after s2_2, 6d
    Voiceprint Enrollment & pgvector Matching :s3_2, after s3_1, 7d
    section Sprint 4: Secretary AI & UI
    Formal Corporate Minutes Prompt Pipeline  :s4_1, after s3_2, 5d
    Dashboard UI: Live Bot Status & Attendee Map:s4_2, after s4_1, 6d
```

### Sprint 1: Headless Bot Runner & Audio Sink (Weeks 1–2)
- **Goal:** Deploy a standalone Docker container (`meeting-bot`) running headless Chromium with a virtual audio loopback device (`snd-aloop` / PulseAudio).
- **Deliverables:**
  - `docker/bot/Dockerfile` containing Chromium, Node.js/Puppeteer, and PulseAudio.
  - Go endpoint: `POST /api/v1/meetings/join` accepting `{ url: "https://meet.google.com/xyz-abcd-efg" }`.
  - Captures call audio into an uncompressed 16kHz WAV file without human intervention.
- **Definition of Done:** Pushing a Meet URL causes a container to join, record audio for 5 minutes, leave, and save the audio file to `/app/recordings`.

### Sprint 2: Platform Adapters & Live Speaker Sniffer (Weeks 3–4)
- **Goal:** Extract real-time speaker metadata directly from the call UI for Google Meet, MS Teams, and Zoom.
- **Deliverables:**
  - Puppeteer adapters handling lobby admission, camera/mic mute toggles, and screen prompts.
  - Active-speaker observer emitting `{ timestamp_ms, speaker_name }` streams to the Go backend.
  - Meeting termination detection (host ends call or participant count drops to 1).
- **Definition of Done:** When Alice speaks in Google Meet, the bot captures audio and records an active-speaker DOM marker for Alice matching the exact timestamp.

### Sprint 3: Identity Resolution & Voiceprint Embeddings (Weeks 5–6)
- **Goal:** Replace `Speaker 00` / `Speaker 1` with verified participant names across the pipeline.
- **Deliverables:**
  - Turn alignment algorithm mapping DOM active-speaker events to Pyannote acoustic turns.
  - 512-dimension voiceprint embedding generator (Pyannote `Embedding`).
  - `speaker_profiles` table with cosine similarity matching in `pgvector`.
- **Definition of Done:** If John Doe is identified once in a meeting, future meetings automatically recognize his voice without manual intervention ($>85\%$ accuracy).

### Sprint 4: Secretary AI & Executive Minutes Presentation (Weeks 7–8)
- **Goal:** Transform output into executive corporate minutes and provide team UI controls.
- **Deliverables:**
  - Structured prompt pipeline producing:
    - Attendees vs. Apologies (Invited minus Present)
    - Discussion points mapped to named contributors
    - Action items with explicit owners and ISO-8601 deadlines
  - UI additions: Bot status indicator (`Joining...`, `In Meeting`, `Processing`), speaker management screen, and one-click PDF export.
- **Definition of Done:** Transcripts show named dialog (`John Doe: "Let's review the budget"`), and export produces an executive PDF with verified attendees, decisions, and assigned action items.

---

## 8. Risk Management & Mitigation Matrix

| Risk | Impact | Likelihood | Mitigation Strategy |
| :--- | :--- | :--- | :--- |
| **Meeting Lobby Rejection** (Host does not admit bot) | High | Medium | Bot uses recognizable corporate display name (e.g. `Techyz Note Taker (Invited by John)`); UI provides manual upload fallback. |
| **Platform DOM Changes** (Google Meet updates CSS classes) | Medium | Medium | Decouple DOM selectors into versioned JSON configs; use heuristic attributes (`[data-self-name]`, `aria-label`) rather than obfuscated class names. |
| **Simultaneous Speakers** (Cross-talk overlap) | Medium | High | Combine DOM active-speaker signals with Pyannote overlap detection; mark multi-speaker turns with dual attribution. |
| **Voiceprint Drift** (Microphone change or sickness) | Low | Medium | Update profile vectors using a moving centroid average rather than a single sample; allow 1-click re-attribution in the UI. |

---

## 9. Next Steps & Team Handoff

1. **Review & Approval:** Align with product and infrastructure leads on the proposed sprint milestones.
2. **Repository Scaffolding:** Create `services/bot` directory for the headless Chromium bot container.
3. **Database Migration:** Apply migration `000008_meeting_bot_and_voiceprints.up.sql`.
4. **Kickoff Sprint 1:** Build the Google Meet headless browser ingress service.
