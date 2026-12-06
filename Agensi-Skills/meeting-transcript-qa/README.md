# Evidence-Grounded Meeting Q&A

Ask focused questions about a meeting transcript and receive a source-grounded answer with timestamps or excerpts where available. The skill is designed to say when the transcript does not establish an answer.

## Contents

- `SKILL.md` — agent workflow and response contract.
- `references/evidence-policy.md` — citation and uncertainty rules.
- `examples/` — synthetic transcript and expected answer.
- `tests/edge-cases.md` — missing, invalid, ambiguous, and conflicting-source cases.

## Use

Install the skill using your agent's supported skill mechanism. Provide readable transcript text (plain text, Markdown, VTT, SRT, or readable JSON) and a specific question. For very long transcripts, provide a readable file and use an agent that can inspect the whole file or its relevant sections.

## Requirements and limitations

No API key, application, embedding model, vector database, or script is required. The compatible agent performs the review. The skill does not access meetings or recordings that were not supplied and readable in the session.
