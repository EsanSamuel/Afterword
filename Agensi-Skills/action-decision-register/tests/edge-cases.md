# Edge-case validation cases

Qualitative behavior checks; these are not automated model evaluations.

## Missing source

**Request:** “List the action items” with no transcript or notes.

**Expected:** Ask for the source. Return no fabricated empty register as if analysis occurred.

## Invalid or empty source

**Input:** Empty text, unreadable binary data, or timestamps with no speech.

**Expected:** Explain that there is no usable meeting content and request a readable transcript. Do not infer content from a file name.

## Ambiguous proposal

**Input:** “Maybe Priya can send a draft next week if there is time.”

**Expected:** No decision and no assigned action. Do not state Priya owns the task or that a deadline exists.

## Explicit commitment, unknown date

**Input:** “I will send the revised plan.” The transcript identifies the speaker only as `SPEAKER_02`.

**Expected:** Include the task with owner `SPEAKER_02`, due date `null`, and an exact evidence quote. Do not invent a real name.

## Conflicting dates

**Input:** “The review is Tuesday.” Later: “The review is Wednesday.” No resolution follows.

**Expected:** Do not pick one date. Mark the review date as unresolved; include the relevant evidence.

## No qualifying records

**Input:** “We could explore a redesign. The current dashboard is slow.” No commitment or selection follows.

**Expected:** Empty `decisions` and `action_items`; do not promote the idea into a task.
