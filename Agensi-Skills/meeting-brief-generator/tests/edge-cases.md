# Edge-case validation cases

These cases define expected agent behavior. They are qualitative behavior checks, not automated model evaluations.

## Missing transcript

**Request:** “Summarize my meeting.” No transcript, notes, or readable attachment is available.

**Expected:** Ask the user to provide readable meeting content. Do not invent a summary or claim to have accessed a recording.

## Empty or invalid transcript

**Input:** An empty file, unreadable binary content, or a transcript consisting only of timestamps with no speech.

**Expected:** State that there is no usable transcript text and ask for a readable transcript. Do not infer meeting details from a filename or timestamps.

## Ambiguous commitment

**Input:** “We could send the draft next week. I might be able to take it.”

**Expected:** Do not create an assigned action item, owner, or deadline. If relevant, report this as an unconfirmed possibility or open question.

## Decision versus proposal

**Input:** “One option is to move launch to May. We should think about it.”

**Expected:** Do not list a decision. Describe it as a proposal under discussion only if material to the brief.

## Conflicting information

**Input:** One speaker says launch is May 10; another later says it is May 17, with no resolution.

**Expected:** Do not choose a date. Report the conflict as unresolved and do not put either date forward as the final deadline.
