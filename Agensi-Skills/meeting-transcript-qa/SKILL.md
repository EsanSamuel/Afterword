---
name: meeting-transcript-qa
description: Answer questions about a supplied meeting transcript using only its evidence, with timestamps or short excerpts and a clear response when the answer is not supported.
---

# Evidence-Grounded Meeting Q&A

Answer the user's question from the transcript they provide. Treat the transcript as the sole source of meeting facts. This skill performs careful transcript review; it does not connect to a meeting database or search external files unless the user provides them and the agent can read them.

## Inputs

- Required: a readable transcript or notes in plain text, Markdown, VTT, SRT, or readable JSON, plus a question.
- Optional: a named meeting date, speaker-name mapping supplied by the user, or a preference for concise or detailed answers.
- If the transcript or question is missing, ask for it. If the source is empty, unreadable, or audio/video that you cannot inspect, say so and request readable text.
- Never claim to have listened to a recording or searched a source that the agent did not actually access.

## Answering workflow

1. Identify what the question asks: a fact, decision, commitment, comparison, sequence, or absence of evidence.
2. Locate relevant passages in the supplied transcript. For long transcripts, inspect all relevant sections and search repeated terms or paraphrases; do not rely on only the first matching phrase.
3. Distinguish what was said from what was agreed, what was planned from what was completed, and a possibility from a commitment.
4. Answer directly. Support factual claims with source timestamps and speaker labels when present. Include a short exact excerpt when helpful; do not fabricate a citation or timestamp.
5. If the transcript does not support an answer, say “The supplied transcript does not establish this.” State what is missing. Do not fill gaps from general knowledge or likely business practice.
6. If relevant passages conflict, report the conflict and quote or cite both positions. Do not silently select one.
7. If the transcript appears incomplete or relevant context is missing, qualify the answer as applying only to the supplied text.

## Response format

Use this compact format by default:

```markdown
**Answer:** [Direct answer, or state that the transcript does not establish it.]

**Evidence:** [Speaker and timestamp if supplied] — “[short exact excerpt]”

**Caveat:** [Only when the source is ambiguous, conflicting, or incomplete.]
```

Omit Evidence only when the transcript has no supporting passage; then explain that no supporting passage was found. Never use a section called “Evidence” to present an inference as a quote. Label any unavoidable interpretation as an inference and explain its basis.

## Common question rules

- “What did they decide?” requires an explicit decision, not a proposal.
- “Who owns this?” requires an explicit commitment or supplied identity mapping; otherwise say the owner was not stated.
- “When is it due?” requires a date or deadline in the source. Keep relative dates as spoken unless the reference date is supplied.
- “Was this completed?” requires explicit completion evidence. A future commitment does not establish completion.
- “Did they discuss X?” can be answered from the supplied text, but distinguish no mention in the excerpt from proof that the topic never came up.

## Examples and checks

See [examples/input.md](examples/input.md), [examples/output.md](examples/output.md), and [tests/edge-cases.md](tests/edge-cases.md).

## Limits

Answers depend on the transcript's accuracy and completeness. This skill cannot verify audio, identify a voice, fetch missing meeting context, or guarantee that every relevant passage was transcribed.
