---
name: meeting-brief-generator
description: Turn a supplied meeting transcript into a concise, evidence-grounded brief with discussion points, explicit decisions, action items, and open questions.
---

# Meeting Brief Generator

Create a readable meeting brief from a transcript supplied by the user. Work from the supplied content only. Do not claim to transcribe audio, identify a real person by voice, access a meeting platform, or save work to an external service.

## When to use

Use this skill when the user provides a meeting transcript, transcript file, or rough meeting notes and asks for a summary, minutes, or shareable meeting report. If they ask only for tasks and decisions, prefer an action register format. If they ask a question about the meeting, answer that question directly and cite evidence rather than producing a full brief.

## Inputs

- Required: transcript or notes in plain text, Markdown, VTT, SRT, or readable JSON.
- Optional: meeting title, date, audience, desired length, tone, and preferred output format.
- Speaker IDs and timestamps may be absent. Preserve supplied labels and times; never infer them.

If no transcript or notes are supplied, ask the user to provide them. If the provided material is empty, unreadable, or only an audio/video attachment that you cannot inspect, explain the limitation and request a readable transcript. Do not pretend to have processed audio.

## Workflow

1. Read the complete supplied material, preserving its chronology and speaker labels.
2. Separate discussion, proposals, confirmed decisions, assigned work, and unresolved questions.
3. Include a decision only when the transcript shows a clear agreement, approval, or choice. A suggestion or preference is not a decision by itself.
4. Include an action only when a concrete task was assigned or explicitly agreed. Quote the owner and deadline only when stated. Use “Owner not stated” or “Deadline not stated” where useful; do not guess.
5. Draft the brief using the output structure below. Merge repeated points without losing meaningful disagreement or conditions.
6. Check every named person, date, number, commitment, and outcome against the source. Remove unsupported details.
7. If a key point is ambiguous, put it under Open questions and describe the ambiguity plainly.

## Output structure

Use Markdown with these headings, omitting a heading when its section has no supported content:

```markdown
# [Meeting title, if supplied]

## Overview
[Two to four concise sentences. If the purpose or outcome is unclear, say so.]

## Key discussion points
- **[Short topic]:** [Accurate description, including material caveats or disagreement.]

## Decisions
- [Explicit decision. Include speaker and timestamp only if present.]

## Action items
- [Task] — Owner: [stated owner or “not stated”]; Due: [stated date or “not stated”].

## Open questions and next steps
- [Unresolved issue or explicitly planned next step.]
```

When the user requests another format, follow it while preserving these evidence rules. Do not add boilerplate sections with “none” unless the user asks for a fixed template. Distinguish “No decision stated” from “no decision was made” when the transcript may be incomplete.

## Handling uncertainty

- Keep uncertain claims out of the overview as facts; label them as unclear or omit them.
- Do not convert “maybe,” “could,” “we should consider,” or a question into a commitment.
- Do not resolve conflicting statements on the participants’ behalf. Report the conflict or ask for clarification.
- Do not assign a speaker to an unlabeled statement based on writing style or surrounding context.
- Keep short excerpts in quotation marks only when they are exact source wording.

## Examples

See [examples/input.md](examples/input.md), [examples/output.md](examples/output.md), and [references/quality-check.md](references/quality-check.md).

## Limits

This skill analyzes readable transcript text. Transcription, diarization, and speaker identity verification require separate audio tools and are outside this skill. A polished report is still a draft for the user to review.
