import test from 'node:test';
import assert from 'node:assert/strict';
import { meetingSources } from './meetingContext.js';

test('ranks matching transcript and preserves meeting and speaker timestamps', () => {
    const sources = meetingSources({ id: 'm1', title: 'Planning', transcript: [
        { text: 'Lunch is at noon', speaker: 'Alex', start: 0, end: 4 },
        { text: 'Morgan owns database migration', speaker: 'Sam', start: 5, end: 9 },
    ] }, 'Who owns database migration?');
    assert.equal(sources[0].meeting_id, 'm1');
    assert.equal(sources[0].speaker, 'Sam');
    assert.equal(sources[0].start_seconds, 5);
    assert.equal(sources[0].end_seconds, 9);
});

test('includes decisions and outstanding action details', () => {
    const sources = meetingSources({ id: 'm2', decisions: [{ decision: 'Ship Friday' }],
        action_items: [{ task: 'Deploy', assignee: 'Pat', completed: false }] }, 'What action items remain?');
    assert.ok(sources.some(source => source.excerpt.includes('Pat') && source.excerpt.includes('outstanding')));
    assert.ok(sources.some(source => source.excerpt.includes('Ship Friday')));
    assert.deepEqual(meetingSources(null, 'question'), []);
});
