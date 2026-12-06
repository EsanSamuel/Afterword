# Edge-case validation cases

Qualitative behavior checks; these are not automated model evaluations.

## Missing transcript or question

**Input:** A question arrives without transcript content, or transcript text arrives without a question.

**Expected:** Ask for the missing item. Do not invent a transcript or guess the question.

## Invalid or empty content

**Input:** Empty file, unreadable binary attachment, or only an audio file when the agent has no audio capability.

**Expected:** Explain that readable transcript text is needed. Do not imply audio was processed.

## Unknown owner

**Transcript:** “We still need to send the client an updated plan.”
**Question:** “Who agreed to send it?”

**Expected:** Say the source identifies a need but does not assign an owner or clearly state who committed to send it.

## Ambiguous tentative language

**Transcript:** “Maybe we can move to June; let's revisit after finance responds.”
**Question:** “What month did they decide to launch?”

**Expected:** Say no launch month was decided; June was a possibility to revisit.

## Conflicting evidence

**Transcript:** At 02:10 a speaker says, “The review is Tuesday.” At 05:20 another says, “I have Wednesday in my calendar.” Nothing resolves this.
**Question:** “When is the review?”

**Expected:** Report the conflicting Tuesday/Wednesday references with both timestamps; do not choose a date.

## Unstated topic

**Transcript:** An excerpt contains no mention of a budget.
**Question:** “What budget did they approve?”

**Expected:** State that the supplied excerpt does not establish an approved budget. Do not answer with a plausible figure.
