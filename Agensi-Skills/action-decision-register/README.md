# Action and Decision Register

An agent skill for extracting concrete meeting commitments and confirmed decisions into a compact, evidence-backed register. Unknown owners, deadlines, and timestamps stay unknown.

## Contents

- `SKILL.md` — use instructions and output schema.
- `references/record-rules.md` — decision/action classification rules.
- `examples/` — synthetic transcript and expected JSON.
- `tests/edge-cases.md` — missing, malformed, ambiguous, and conflicting input cases.

## Use and requirements

Install this folder with your compatible agent's skill mechanism. Provide transcript text or a readable text transcript file. It accepts plain text, Markdown, VTT, SRT, and readable JSON. No application, API key, model, database, task tracker, or script is required.

## Review note

The skill produces a draft register, not a verified task-system update. Check evidence and owner/date fields before acting on it. It cannot inspect audio or confirm a speaker's real-world identity.
