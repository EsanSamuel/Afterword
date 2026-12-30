const stopWords = new Set('a an the what did do does is are was were we our me my this that about who how when where why in on of to for and or it they them their with from please tell'.split(' '));

function words(text) {
    return new Set((String(text || '').toLowerCase().match(/[\p{L}\p{N}]+/gu) || [])
        .filter(word => word.length > 2 && !stopWords.has(word))
        .map(word => word.length > 4 && word.endsWith('s') ? word.slice(0, -1) : word));
}

// Build excerpts from the currently displayed meeting, retaining transcript times.
export function meetingSources(meeting, question, history = []) {
    if (!meeting?.id) return [];
    const base = { meeting_id: meeting.id, meeting_title: meeting.title || 'Meeting' };
    const candidates = [];
    let chunk = null;
    const flush = () => { if (chunk) candidates.push(chunk); chunk = null; };
    for (const segment of meeting.transcript || []) {
        const text = String(segment.text || '').trim();
        if (!text) continue;
        const speaker = segment.speaker || segment.speaker_id || '';
        const line = speaker ? `${speaker}: ${text}` : text;
        if (chunk && (chunk.excerpt.length + line.length > 1000 || chunk.speaker !== speaker)) flush();
        if (!chunk) chunk = { ...base, speaker, excerpt: '', start_seconds: segment.start ?? segment.start_time, end_seconds: segment.end ?? segment.end_time };
        chunk.excerpt += `${chunk.excerpt ? '\n' : ''}${line}`;
        chunk.end_seconds = segment.end ?? segment.end_time ?? chunk.end_seconds;
    }
    flush();
    if (meeting.summary?.trim()) candidates.push({ ...base, excerpt: `Meeting summary: ${meeting.summary.trim()}` });
    for (const item of meeting.decisions || []) {
        const text = item.decision || item.text;
        if (text) candidates.push({ ...base, excerpt: `Decision: ${text}`, start_seconds: item.timestamp_seconds });
    }
    for (const item of meeting.action_items || []) {
        const text = item.task || item.text;
        if (text) candidates.push({ ...base, excerpt: `Action item: ${text}${item.assignee ? `; assignee: ${item.assignee}` : ''}; ${item.completed ? 'completed' : 'outstanding'}`, start_seconds: item.timestamp_seconds });
    }
    const query = words(question);
    const previous = [...history].reverse().find(turn => turn.role === 'user');
    const prior = words(previous?.text);
    const ranked = candidates.map((source, index) => {
        const terms = words(source.excerpt);
        const summaryBoost = /summari[sz]e|summary|overview/i.test(question) && source.excerpt.startsWith('Meeting summary:') ? 20 : 0;
        const score = summaryBoost + [...query].filter(word => terms.has(word)).length * 3 + [...prior].filter(word => terms.has(word)).length;
        return { source, index, score };
    }).sort((a, b) => b.score - a.score || a.index - b.index);
    let remaining = 10000;
    return ranked.flatMap(({ source }) => {
        if (source.excerpt.length > remaining) return [];
        remaining -= source.excerpt.length;
        return [source];
    });
}
