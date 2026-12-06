# Meeting Brief Generator

An agent skill for turning a supplied meeting transcript into a clear, evidence-grounded brief. It keeps decisions, follow-up tasks, and open questions distinct and avoids filling gaps with invented owners, dates, or outcomes.

## Package contents

- `SKILL.md` — agent instructions and input/output contract.
- `references/quality-check.md` — accuracy and review checklist.
- `examples/` — synthetic sample transcript and expected brief.
- `tests/edge-cases.md` — missing, malformed, and ambiguous input cases with expected handling.

## Use

Install this folder using the skill-loading mechanism supported by your AI agent. Then provide a readable transcript and ask for a meeting brief. Supported source formats are plain text, Markdown, VTT, SRT, and readable JSON. No application, API key, model download, or script is included or required; the compatible agent performs the text analysis.

## Output

Markdown by default. The user may request a different layout, such as an executive email or plain-text minutes. Unsupported information remains marked as unknown or omitted.

## Privacy and limitations

Use only material the user is authorized to share with their agent. This skill does not upload data or connect to meeting services. It cannot transcribe audio, verify voice identity, or guarantee that a transcript is complete or accurate.
