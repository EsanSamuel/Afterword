import { useEffect, useId, useRef, useState } from 'react';
import { api } from './services/api';
import { chat } from './services/chat';
import { meetingSources } from './services/meetingContext';
import AssistantAnswer from './AssistantAnswer';
import './MeetingAssistant.css';

function timestamp(seconds) {
    const value = Number(seconds);
    if (!Number.isFinite(value) || value < 0) return '';
    return `${Math.floor(value / 60)}:${String(Math.floor(value % 60)).padStart(2, '0')}`;
}

export default function MeetingAssistant({ onOpenMeeting, meeting }) {
    const [messages, setMessages] = useState([]);
    const [conversations, setConversations] = useState([]);
    const [activeId, setActiveId] = useState(null);
    const [loading, setLoading] = useState(true);
    const [reload, setReload] = useState(0);
    const [question, setQuestion] = useState('');
    const [sourceId, setSourceId] = useState('');
    const [sourceTitle, setSourceTitle] = useState('');
    const [excerpt, setExcerpt] = useState('');
    const [pending, setPending] = useState(false);
    const [error, setError] = useState('');
    const end = useRef(null);
    const inputId = useId();
    const mounted = useRef(true);
    useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
    useEffect(() => {
        let current = true;
        setLoading(true);
        async function load() {
            try {
                const list = await chat.list(meeting?.id);
                const first = list[0];
                const result = first ? await chat.get(first.id) : null;
                if (!current) return;
                setConversations(list);
                setActiveId(first?.id || null);
                setMessages(result?.messages || []);
                const context = [...(result?.messages || [])].reverse().find(item => item.role === 'user' && item.sources?.length)?.sources[0];
                if (!meeting && context) { setSourceId(context.meeting_id || ''); setSourceTitle(context.meeting_title || ''); setExcerpt(context.excerpt || ''); }
            } catch (err) { if (current) setError(err.message || 'Could not load saved chats.'); }
            finally { if (current) setLoading(false); }
        }
        load();
        return () => { current = false; };
    }, [meeting?.id, reload]);
    useEffect(() => { end.current?.scrollIntoView({ block: 'nearest' }); }, [messages, pending]);

    async function ask(value) {
        const text = value.trim();
        if (!text || pending || loading) return;
        setError('');
        setPending(true);
        try {
            const sources = meeting ? meetingSources(meeting, text, messages) : sourceId.trim() && excerpt.trim() ? [{ meeting_id: sourceId.trim(), meeting_title: sourceTitle.trim(), excerpt: excerpt.trim() }] : [];
            let id = activeId;
            if (!id) {
                const created = await chat.create(meeting?.id, Array.from(text).slice(0, 80).join(''));
                id = created.id;
                if (mounted.current) {
                    setActiveId(id);
                    setConversations(current => [created, ...current]);
                }
            }
            const userMessage = await chat.append(id, { role: 'user', text, sources: meeting ? [] : sources });
            if (mounted.current) { setQuestion(''); setMessages(current => [...current, userMessage]); }
            const response = await api.rag.ask({ question: text, history: messages.map(({ role, text }) => ({ role, text })), sources });
            const answer = await chat.append(id, { role: 'assistant', text: response.answer || 'No answer was returned.', sources: Array.isArray(response.sources) ? response.sources : [] });
            if (mounted.current) setMessages(current => [...current, answer]);
        } catch (err) {
            if (mounted.current) setError(err.message || 'Could not reach the meeting assistant.');
        } finally {
            if (mounted.current) setPending(false);
        }
    }

    function reset() {
        setActiveId(null);
        setMessages([]);
        setQuestion('');
        setError('');
        setSourceId(''); setSourceTitle(''); setExcerpt('');
    }

    async function openConversation(id) {
        if (!id) { reset(); return; }
        setLoading(true); setError('');
        try {
            const result = await chat.get(id);
            if (!mounted.current) return;
            setActiveId(id); setMessages(result.messages || []); setQuestion('');
            const context = [...(result.messages || [])].reverse().find(item => item.role === 'user' && item.sources?.length)?.sources[0];
            if (!meeting) { setSourceId(context?.meeting_id || ''); setSourceTitle(context?.meeting_title || ''); setExcerpt(context?.excerpt || ''); }
        } catch (err) { if (mounted.current) setError(err.message || 'Could not load saved chat.'); }
        finally { if (mounted.current) setLoading(false); }
    }

    return <section className="meeting-assistant">
        <div className="assistant-heading"><div><h1>{meeting ? 'Ask this meeting' : 'Meeting assistant'}</h1><p>{meeting ? 'Ask about this conversation, its decisions and action items.' : 'Ask questions about your meeting history and explore the sources.'}</p></div>
            <button className="text-button" onClick={reset} disabled={pending || loading || !activeId}>New conversation</button></div>
        <div className="assistant-history">
            <label>Saved chats<select value={activeId || ''} disabled={pending || loading} onChange={event => openConversation(event.target.value)}>
                <option value="">New conversation</option>
                {conversations.map(item => <option key={item.id} value={item.id}>{item.title}</option>)}
            </select></label>
            {loading && <small>Loading saved chats…</small>}
        </div>
        <div className="assistant-thread" aria-live="polite" aria-busy={pending}>
            {!loading && !messages.length && <div className="assistant-empty"><h2>What would you like to know?</h2>
                {(meeting ? ['Summarize this meeting.', 'What decisions were made?', 'What action items are still outstanding?'] : ['What did we discuss in my last meeting?', 'What decisions were made recently?', 'What action items are still outstanding?']).map(item =>
                    <button key={item} onClick={() => ask(item)}>{item}</button>)}
            </div>}
            {messages.map((message, index) => <article className={`assistant-message ${message.role}`} key={index}>
                <strong className="assistant-author">{message.role === 'user' ? 'You' : 'Meeting assistant'}</strong>
                {message.role === 'assistant' ? <AssistantAnswer text={message.text} /> : <p>{message.text}</p>}
                {message.sources?.length > 0 && <div className="assistant-sources"><h3>Sources</h3>{message.sources.map((source, i) =>
                    <div className="assistant-source" key={i}>
                        <div className="assistant-source-heading"><span className="source-number">{source.citation_id ?? i + 1}</span>
                            <button onClick={() => onOpenMeeting?.(source.meeting_id)} disabled={!source.meeting_id || !onOpenMeeting}>{source.meeting_title || source.meeting_id || 'Meeting'}</button>
                            {source.start_seconds != null && <span className="source-time">{timestamp(source.start_seconds)}</span>}
                            {source.speaker && <small>{source.speaker}</small>}
                        </div>
                        {source.excerpt && <details><summary>View excerpt</summary><blockquote>
                            {source.excerpt.startsWith('Meeting summary:')
                                ? <AssistantAnswer text={source.excerpt.replace(/^Meeting summary:\s*/, '').replace(/\s+(#{1,6}\s+)/g, '\n$1')} />
                                : source.excerpt}
                        </blockquote></details>}
                    </div>)}</div>}
            </article>)}
            {pending && <p>Searching meeting history…</p>}
            <div ref={end} />
        </div>
        {error && <p className="assistant-error" role="alert">{error} <button className="text-button" onClick={() => setReload(value => value + 1)}>Reload saved chats</button></p>}
        {!meeting && <details className="assistant-compose assistant-context">
            <summary>Meeting context</summary>
            <p>Automatic meeting search is not connected yet. Supply an excerpt to answer from.</p>
            <label>Meeting ID<input value={sourceId} onChange={event => setSourceId(event.target.value)} /></label>
            <label>Meeting title<input value={sourceTitle} onChange={event => setSourceTitle(event.target.value)} /></label>
            <label>Excerpt<textarea value={excerpt} onChange={event => setExcerpt(event.target.value)} /></label>
        </details>}
        <form className="assistant-compose" onSubmit={event => { event.preventDefault(); ask(question); }}>
            <label htmlFor={inputId}>Your question</label>
            <div><input id={inputId} value={question} maxLength={4000} onChange={event => setQuestion(event.target.value)} placeholder={meeting ? 'Ask about this meeting…' : 'Ask about your meetings…'} disabled={pending || loading} />
                <button type="submit" disabled={pending || loading || !question.trim()}>Send</button></div>
        </form>
    </section>;
}
