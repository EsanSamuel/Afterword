---
name: action-decision-register
description: Extract evidence-backed decisions and concrete follow-up actions from a supplied meeting transcript, preserving only owners, dates, and timestamps stated in the source.
---

# Action and Decision Register

Produce a concise, auditable register of decisions and action items from user-provided meeting text. This skill is for operational extraction, not a general meeting recap.

## When to use

Use when the user wants commitments, owners, due dates, decisions, or follow-ups extracted from a transcript or notes. If they ask for a narrative summary or report, provide only a brief context line if needed and do not expand into a full report.

## Inputs and validation

- Required: readable meeting transcript or notes in plain text, Markdown, VTT, SRT, or readable JSON.
- Optional: a desired output format (Markdown table, JSON, CSV-style rows), project conventions, or a request to include source excerpts.
- If content is missing, empty, unreadable, or only an audio/video attachment that you cannot inspect, explain what is needed. Do not claim to process audio.
- Preserve supplied speaker IDs, names, timestamps, and dates. Do not identify unlabeled speakers or resolve relative dates such as “next Friday” without an explicit reference date.

## Extraction rules

1. Read the source before extracting. Keep enough surrounding context to distinguish a commitment from a hypothetical, suggestion, question, rejected idea, or joke.
2. Record a **decision** only when the group or an authorized speaker clearly selected, approved, rejected, or confirmed an outcome. Preserve conditions and dissent.
3. Record an **action** only when a concrete task was assigned or explicitly agreed. “We should,” “could,” or “someone needs to” without assignment/agreement is not an action.
4. Do not infer an owner from who spoke, who proposed the task, or who is normally responsible. Use `null`/“Not stated”.
5. Include a due date only when stated. Do not turn relative dates into calendar dates unless the reference date and timezone are explicit and applicable.
6. Include a timestamp only when available in the source. Keep the source's time basis or format; do not manufacture one.
7. Capture a short exact evidence quote for each record when the text supports it. Quotes must be copied faithfully and kept brief.
8. Deduplicate repeated statements only when they clearly refer to the same commitment or decision. Keep materially revised or conflicting versions distinct and flag the conflict.
9. If nothing qualifies, return empty lists and say that no explicit decisions or assigned actions were found in the supplied text. Do not fill the register with suggestions.

## Default output

Return valid JSON in exactly this shape unless the user requests another format:

```json
{
  "decisions": [
    {
      "decision": "The explicitly selected outcome",
      "timestamp": "00:31",
      "speaker": "Maya",
      "evidence": "Let's start with sales only for two weeks."
    }
  ],
  "action_items": [
    {
      "task": "Prepare the sales onboarding note",
      "owner": "Leo",
      "due_date": "Friday (calendar date not stated)",
      "timestamp": "00:45",
      "evidence": "I can prepare the sales onboarding note. I should have it ready by Friday."
    }
  ],
  "unresolved": [
    {
      "issue": "Who will collect pilot feedback?",
      "evidence": "We haven't decided who will collect the feedback yet."
    }
  ]
}
```

Use JSON `null` for unknown speaker, owner, date, or timestamp. If the transcript lacks timestamps, do not add a timestamp property with an invented value; use `null` for schema consistency. Keep records focused and do not add unsupported status or priority fields. If the user asks for CSV, make nulls blank and quote/escape values correctly.

## Ambiguity and conflicts

- A proposal is not a decision until the source confirms it.
- A volunteered task may be an action even without an explicit “assigned” phrase, but only if the person clearly commits to doing it.
- A conditional commitment remains conditional; include the condition in the task text or unresolved notes.
- Conflicting owners, dates, or outcomes should be marked unresolved; do not choose one.
- If a task is clear but the owner is not, include it with `owner: null` only when the group explicitly agreed that the task will be done.

## Examples and QA

See [examples/input.md](examples/input.md), [examples/output.json](examples/output.json), and [tests/edge-cases.md](tests/edge-cases.md).

## Limits

This skill extracts from readable text only. It does not transcribe or diarize audio, verify identity, update a task tracker, or provide legal proof that a statement was made. The register should be reviewed against the source before operational use.
