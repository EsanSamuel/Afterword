# Meeting assistant integration

The backend uses Go, Gin, PostgreSQL with sqlc and pgvector, and Redis/Asynq. Meeting summaries, decisions, action items and transcript segments are stored in PostgreSQL. The existing LLM service exposes generation and embedding methods and supports Ollama. The existing transcript chunking method also starts an asynchronous vector indexing goroutine.

## Implemented so far

- `internal/rag` contains a standalone transcript chunker and an answer generator that accepts retrieved sources and uses the existing LLM interface. Returned citations are selected from supplied sources.
- The embedding helper validates dimensions and vector values, retries failures and caches a bounded number of results in memory.
- The desktop frontend has a Meeting assistant view with conversation input, follow-up requests, source links and a manual meeting-context field.
- Each meeting now has an **Ask this meeting** tab. It selects excerpts from the loaded transcript, summary, decisions and action items and sends them to the answer endpoint. Follow-up history is retained while viewing that meeting.
- `POST /api/v1/rag/ask` accepts `question`, optional `history` and `sources`. It returns `answer` and `sources`. Each source contains `meeting_id`, `meeting_title`, `excerpt` and optional `speaker`, `start_seconds` and `end_seconds`. The endpoint uses supplied excerpts and does not search stored meetings.

## Integration status

Durable ingestion, vector metadata migration, automatic cross-meeting retrieval and conversation storage remain pending. The per-meeting tab uses local keyword ranking of loaded content with a bounded context budget. The global assistant can answer from manually supplied excerpts. Existing vector rows use a fixed 384-dimensional column. Changing the embedding model requires matching dimensions and reindexing existing content.

## Local checks

From the backend directory run `go test ./internal/rag`. From `desktop/client/frontend` run `npm.cmd run build` on Windows. Existing application settings include `OLLAMA_BASE_URL`, `OLLAMA_MODEL` and `OLLAMA_EMBED_MODEL`.

Set `RAG_MAX_CONTEXT_RUNES` to a positive integer to override the default excerpt budget of 12000 characters.
