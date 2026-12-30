import { useEffect, useMemo, useRef, useState } from 'react';
import './App.css';
import { api, getApiBaseUrl, getMeetingAudioUrl } from './services/api';
import { AuthProvider, useAuth } from './AuthContext';
import Login from './Login';
import Icon from './Icon';
import MeetingAssistant from './MeetingAssistant';
import AISettings from './AISettings';
import { MotionToggle, MagneticButton, HoldConfirm, GlideTabs, OriginMenu, ExpandSearch, SkeletonHandoff, VelocitySeek, LiquidHeart } from './MotionControls';

const navItems = [
    { id: 'overview', label: 'Home', icon: 'home' },
    { id: 'meetings', label: 'Conversations', icon: 'meetings' },
    { id: 'assistant', label: 'Meeting assistant', icon: 'spark' },
    { id: 'actions', label: 'Action items', icon: 'actions' },
    { id: 'settings', label: 'Settings', icon: 'settings' },
];

function groupTranscript(transcript = []) {
    return transcript.reduce((groups, segment) => {
        const speaker = segment.speaker || 'Unknown speaker';
        const last = groups[groups.length - 1];
        if (last && last.speaker === speaker) last.segments.push(segment);
        else groups.push({ speaker, segments: [segment] });
        return groups;
    }, []);
}

function JoinBotButton({ onClick }) {
    return <button className="record-button bot-button" onClick={onClick}><Icon name="bot" size={16} />Invite notetaker</button>;
}

function formatTodayDate() {
    return new Date().toLocaleDateString('en-US', {
        weekday: 'long',
        month: 'long',
        day: 'numeric',
        year: 'numeric'
    });
}

function getGreeting() {
    const hour = new Date().getHours();
    if (hour < 12) return 'Good morning';
    if (hour < 17) return 'Good afternoon';
    return 'Good evening';
}

function formatDuration(seconds = 0) {
    const minutes = Math.floor(seconds / 60);
    return `${minutes} min`;
}

function formatMeetingDate(meeting) {
    const value = meeting?.date || meeting?.started_at;
    if (!value) return 'Date unavailable';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return String(value);
    return date.toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
}

function getLibraryTitle(meeting) {
    const original = (meeting?.title || '').trim();
    const uuidMatch = original.match(/[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}/i);
    if (uuidMatch) {
        const name = original.slice(uuidMatch.index + uuidMatch[0].length)
            .replace(/\.[a-z0-9]{2,5}$/i, '')
            .replace(/[_.-]+/g, ' ')
            .trim();
        return name ? `Meeting with ${name}` : 'Recorded meeting';
    }
    if (/^audio\s*\(/i.test(original)) {
        const copyNumber = original.match(/\((\d+)\)/)?.[1];
        return copyNumber ? `Audio recording ${copyNumber}` : 'Audio recording';
    }
    return original.replace(/\.[a-z0-9]{2,5}$/i, '').replace(/[_]+/g, ' ') || 'Untitled conversation';
}

function formatTime(seconds = 0) {
    const minutes = Math.floor(seconds / 60);
    const remaining = Math.floor(seconds % 60).toString().padStart(2, '0');
    return `${minutes}:${remaining}`;
}

function getInitials(name = '') {
    const parts = name.trim().split(/\s+/).filter(Boolean);
    if (!parts.length) return '?';
    if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
    return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase();
}

function getAvatarColor(name = '') {
    const colors = [
        '#345da5', '#5266ad', '#536879', '#a05c43', '#97643e',
        '#3b647e', '#715b4a', '#62719c', '#a35358', '#445576'
    ];
    let hash = 0;
    for (let i = 0; i < name.length; i++) {
        hash = name.charCodeAt(i) + ((hash << 5) - hash);
    }
    return colors[Math.abs(hash) % colors.length];
}

function formatParticipantTime(timestamp) {
    if (!timestamp) return '';
    try {
        const d = new Date(timestamp);
        if (isNaN(d.getTime())) return '';
        return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    } catch {
        return '';
    }
}

function normalizeMeeting(meeting) {
    const transcript = (meeting.transcript || meeting.transcript_segments || []).map((segment) => ({
        ...segment,
        start: segment.start ?? segment.start_time ?? 0,
        end: segment.end ?? segment.end_time ?? 0,
        speaker: segment.speaker || segment.speaker_id || 'Unknown speaker',
    }));
    return { ...meeting, transcript, decisions: meeting.decisions || [], action_items: meeting.action_items || [], participants: meeting.participants || [] };
}

// Flags common virtual-loopback devices so the UI can point the user toward them
// and so startRecording can decide whether to disable echoCancellation.
function isLikelyVirtualDevice(label = '') {
    return /cable|blackhole|loopback|virtual/i.test(label);
}

// --- AI summary formatting helpers -----------------------------------------

function renderInlineMarkdown(text) {
    const parts = text.split(/(\*\*[^*]+\*\*)/g).filter(Boolean);
    return parts.map((part, index) =>
        part.startsWith('**') && part.endsWith('**')
            ? <strong key={index}>{part.slice(2, -2)}</strong>
            : <span key={index}>{part}</span>
    );
}

function renderSummaryBlocks(body) {
    const lines = body.split('\n');
    const blocks = [];
    let paragraph = [];
    let list = null;
    const flushParagraph = () => {
        const text = paragraph.join(' ').trim();
        if (text) blocks.push({ type: 'para', text });
        paragraph = [];
    };
    const flushList = () => {
        if (list?.items.length) blocks.push(list);
        list = null;
    };

    lines.forEach((rawLine) => {
        const line = rawLine.trim();
        if (!line) {
            flushParagraph();
            return;
        }

        const marker = line.match(/^([-*+•–]|\d{1,2}[.)])\s+(.+)$/);
        if (marker) {
            flushParagraph();
            const type = /^\d/.test(marker[1]) ? 'ordered-list' : 'list';
            if (list && list.type !== type) flushList();
            if (!list) list = { type, items: [] };
            list.items.push(marker[2]);
            return;
        }

        // Wrapped lines after a bullet belong to that item when they are indented.
        if (list && /^\s{2,}/.test(rawLine)) {
            list.items[list.items.length - 1] += ` ${line}`;
            return;
        }
        flushList();
        paragraph.push(line.replace(/^#{1,6}\s*/, ''));
    });
    flushParagraph();
    flushList();

    return blocks.map((block, index) => block.type === 'list' || block.type === 'ordered-list'
        ? block.type === 'ordered-list'
            ? <ol className="summary-list" key={index}>{block.items.map((item, itemIndex) => <li key={itemIndex}>{renderInlineMarkdown(item)}</li>)}</ol>
            : <ul className="summary-list" key={index}>{block.items.map((item, itemIndex) => <li key={itemIndex}>{renderInlineMarkdown(item)}</li>)}</ul>
        : <p key={index}>{renderInlineMarkdown(block.text)}</p>
    );
}

function parseSummarySections(summary) {
    if (!summary) return [];
    const titleAliases = {
        overview: 'Overview',
        'meeting overview': 'Overview',
        'key discussion points': 'Key discussion points',
        'discussion points': 'Key discussion points',
        'key takeaways': 'Key takeaways',
        'decisions': 'Decisions',
        'decisions made': 'Decisions',
        'key decisions': 'Decisions',
        'action items': 'Action items',
        'next actions': 'Action items',
        'open questions / next steps': 'Next steps & open questions',
        'open questions and next steps': 'Next steps & open questions',
        'open questions & next steps': 'Next steps & open questions',
        'open questions': 'Next steps & open questions',
        'next steps': 'Next steps & open questions',
        'final outcome / conclusion': 'Conclusion',
        'outcome / conclusion': 'Conclusion',
        conclusion: 'Conclusion',
        participants: 'Participants',
    };
    const lines = summary.replace(/\r\n/g, '\n').split('\n');
    const sections = [];
    let title = null;
    let bodyLines = [];
    const flush = () => {
        const body = bodyLines.join('\n').trim();
        if (body) sections.push({ id: sections.length, title, body });
        bodyLines = [];
    };

    lines.forEach((line) => {
        const trimmed = line.trim();
        if (!trimmed || /^-{3,}$/.test(trimmed)) {
            if (/^-{3,}$/.test(trimmed)) flush();
            else bodyLines.push('');
            return;
        }

        const hasMarkdownHeading = /^#{1,6}\s*/.test(trimmed);
        const headingText = trimmed
            .replace(/^#{1,6}\s*/, '')
            .replace(/^\d{1,2}[.)]\s*/, '')
            .replace(/^\*\*(.+)\*\*$/, '$1')
            .replace(/:$/, '')
            .trim();
        const key = headingText.toLowerCase().replace(/\s+/g, ' ');
        const canonicalTitle = titleAliases[key];
        const looksLikeHeading = hasMarkdownHeading || Boolean(canonicalTitle)
            || key === 'summary' || key === 'meeting summary'
            || (/^[A-Z][\w &/'’()-]{1,48}:$/.test(trimmed) && !/^\d+[.)]\s/.test(trimmed));

        if (!looksLikeHeading) {
            bodyLines.push(line);
            return;
        }

        flush();
        if (key === 'summary' || key === 'meeting summary') {
            title = null;
            return;
        }
        title = canonicalTitle || headingText.replace(/\b\w/g, (letter) => letter.toUpperCase());
    });
    flush();
    return sections;
}

function getSummaryExcerpt(summary, maxLength = 160) {
    if (!summary) return '';
    const sections = parseSummarySections(summary);
    const overview = sections.find((section) => section.title === 'Overview')
        || sections.find((section) => section.body.trim())
        || null;
    if (!overview) return '';
    const plain = overview.body
        .replace(/^\s*(?:MEETING SUMMARY|SUMMARY)\s*/i, '')
        .replace(/^\d{1,2}[.)]\s*/gm, '')
        .replace(/\*\*([^*]+)\*\*/g, '$1')
        .replace(/^\s*[-*+•]\s*/gm, '')
        .replace(/\n+/g, ' ')
        .replace(/\s+/g, ' ')
        .trim();
    return plain.length > maxLength ? `${plain.slice(0, maxLength).trim()}…` : plain;
}

function SummaryContent({ summary }) {
    const sections = parseSummarySections(summary);
    if (!sections.length) return null;
    return <div className="summary-content">
        {sections.map((section) => (
            <div className="summary-section" key={section.id}>
                {section.title && <h4>{section.title}</h4>}
                {renderSummaryBlocks(section.body)}
            </div>
        ))}
    </div>;
}

// -----------------------------------------------------------------------------

function getInitialTheme() {
    try {
        const saved = localStorage.getItem('afterword.theme');
        if (saved === 'dark' || saved === 'light') return saved;
        if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
            return 'dark';
        }
    } catch {
        // storage or matchMedia unavailable
    }
    return 'light';
}

// Top-level export: gate the whole app behind a session before anything
// that talks to protected routes gets a chance to render.
export default function App() {
    const [theme, setTheme] = useState(getInitialTheme);

    useEffect(() => {
        document.documentElement.setAttribute('data-theme', theme);
        try {
            localStorage.setItem('afterword.theme', theme);
        } catch {
            // ignore
        }
    }, [theme]);

    function toggleTheme() {
        setTheme((prev) => (prev === 'dark' ? 'light' : 'dark'));
    }

    return (
        <AuthProvider>
            <AuthGate theme={theme} toggleTheme={toggleTheme} setTheme={setTheme} />
        </AuthProvider>
    );
}

function AuthGate({ theme, toggleTheme, setTheme }) {
    const { status } = useAuth();
    if (status === 'loading') return <div className="auth-loading">Loading…</div>;
    if (status === 'unauthenticated' && !(import.meta.env.DEV && window.location.hash === '#ui-preview')) {
        return <Login theme={theme} toggleTheme={toggleTheme} />;
    }
    return <AppShell theme={theme} toggleTheme={toggleTheme} setTheme={setTheme} />;
}

function AppShell({ theme, toggleTheme, setTheme }) {
    const { user, logout } = useAuth();
    const [view, setView] = useState('overview');
    const [meetings, setMeetings] = useState([]);
    const [selectedId, setSelectedId] = useState(null);
    const [query, setQuery] = useState('');
    const [searchFocus, setSearchFocus] = useState(0);
    const [loadingMeetings, setLoadingMeetings] = useState(true);
    const [favoritesOnly, setFavoritesOnly] = useState(false);
    const [favorites, setFavorites] = useState(() => {
        try { const saved = JSON.parse(localStorage.getItem('afterword.favoriteMeetings') || '[]'); return Array.isArray(saved) ? saved : []; } catch { return []; }
    });
    function toggleFavorite(id) {
        setFavorites(current => {
            const next = current.includes(id) ? current.filter(value => value !== id) : [...current, id];
            localStorage.setItem('afterword.favoriteMeetings', JSON.stringify(next));
            return next;
        });
    }
    const [apiOnline, setApiOnline] = useState(false);
    const [uploading, setUploading] = useState(false);
    const [importTranscript, setImportTranscript] = useState([]);
    const [meetUrl, setMeetUrl] = useState('');
    const [teamsUrl, setTeamsUrl] = useState('');
    const [zoomUrl, setZoomUrl] = useState('');
    const [joinBotModalOpen, setJoinBotModalOpen] = useState(false);
    const [selectedBotProvider, setSelectedBotProvider] = useState('google-meet');
    const [joiningBot, setJoiningBot] = useState(false);
    const [liveBotMeetingId, setLiveBotMeetingId] = useState(null);
    const [liveBotTranscript, setLiveBotTranscript] = useState([]);
    const [notice, setNotice] = useState('');
    const [apiBaseUrl, setApiBaseUrl] = useState(getApiBaseUrl);
    const [workspaceName, setWorkspaceName] = useState(() => localStorage.getItem('afterword.workspaceName') || '');
    const [recording, setRecording] = useState(false);
    const [recordingSeconds, setRecordingSeconds] = useState(0);
    const [editingMeetingTitle, setEditingMeetingTitle] = useState(false);
    const [meetingTitleDraft, setMeetingTitleDraft] = useState('');
    const [audioDevices, setAudioDevices] = useState([]);
    const [microphoneDeviceId, setMicrophoneDeviceId] = useState(
        () => localStorage.getItem('afterword.microphoneDeviceId') || ''
    );
    const [generatingSummary, setGeneratingSummary] = useState(false);
    const [retryingTranscriptPersistence, setRetryingTranscriptPersistence] = useState(false);
    const fileInput = useRef(null);
    const recorderRef = useRef(null);
    const streamRef = useRef(null);
    const sourceStreamsRef = useRef([]);
    const audioContextRef = useRef(null);
    const recordingChunksRef = useRef([]);
    const recordingTimerRef = useRef(null);
    const meetProgressTimerRef = useRef(null);
    const audioMonitorTimerRef = useRef(null);
    const audioSignalDetectedRef = useRef(false);

    useEffect(() => {
        if (!joiningBot || !liveBotMeetingId) return undefined;
        let active = true;
        const refreshLiveTranscript = async () => {
            try {
                const transcript = await api.transcript.list(liveBotMeetingId);
                if (active) setLiveBotTranscript(Array.isArray(transcript) ? transcript : []);
            } catch {
                // The meeting row may not exist until the backend accepts the bot request.
            }
        };
        refreshLiveTranscript();
        const interval = window.setInterval(refreshLiveTranscript, 5000);
        return () => {
            active = false;
            window.clearInterval(interval);
        };
    }, [joiningBot, liveBotMeetingId]);

    async function loadMeetingsFromDatabase() {
        setLoadingMeetings(true);
        try {
            const items = await api.meetings.list();
            const databaseMeetings = Array.isArray(items) ? items.map(normalizeMeeting) : [];
            setApiOnline(true);
            setMeetings(databaseMeetings);
            setSelectedId((current) => current && databaseMeetings.some((meeting) => meeting.id === current) ? current : databaseMeetings[0]?.id || null);
            setNotice(databaseMeetings.length ? `Loaded ${databaseMeetings.length} meeting${databaseMeetings.length === 1 ? '' : 's'} from the database.` : 'The database returned no meetings.');
        } catch (error) {
            setApiOnline(false);
            setMeetings([]);
            setSelectedId(null);
            setNotice(error instanceof Error ? `GET /api/v1/meetings failed: ${error.message}` : 'GET /api/v1/meetings failed.');
            console.error('Failed to load meetings from GET /api/v1/meetings', error);
        } finally {
            setLoadingMeetings(false);
        }
    }

    useEffect(() => {
        let cancelled = false;
        async function loadDatabaseMeetings() {
            try {
                await api.health();
                if (cancelled) return;
                await loadMeetingsFromDatabase();
            } catch (error) {
                if (cancelled) return;
                setApiOnline(false);
                setMeetings([]);
                setSelectedId(null);
                setLoadingMeetings(false);
                setNotice(error instanceof Error ? `Could not load meetings: ${error.message}` : 'Could not load meetings from the backend.');
                console.error('Failed to load meetings from the backend', error);
            }
        }
        loadDatabaseMeetings();
        return () => { cancelled = true; };
    }, []);

    useEffect(() => {
        if (!notice || /failed|could not|denied|error/i.test(notice)) return undefined;
        const timeout = window.setTimeout(() => setNotice(''), 4500);
        return () => window.clearTimeout(timeout);
    }, [notice]);

    useEffect(() => {
        if (!apiOnline || !selectedId || String(selectedId).startsWith('demo-')) return;
        Promise.all([
            api.meetings.get(selectedId),
            api.transcript.list(selectedId),
            api.meetings.decisions.list(selectedId),
            api.meetings.actionItems.list(selectedId),
            api.meetings.participants.list(selectedId).catch(() => []),
        ]).then(([meeting, transcript, decisions, actionItems, participants]) => {
            setMeetings((current) => current.map((item) => item.id === selectedId ? normalizeMeeting({ ...item, ...meeting, transcript, decisions, action_items: actionItems, participants }) : item));
        }).catch(() => setNotice('Some meeting details could not be loaded.'));
    }, [apiOnline, selectedId]);

    // Enumerate audio input devices so the user can pick a virtual loopback
    // device (VB-Cable / BlackHole) instead of the physical mic, avoiding
    // the exclusive-access conflict with Meet.
    useEffect(() => {
        async function loadAudioDevices() {
            try {
                // Device labels are only populated after a permission grant, so
                // request a throwaway stream first if we don't have labels yet.
                const devices = await navigator.mediaDevices.enumerateDevices();
                const inputs = devices.filter((device) => device.kind === 'audioinput');
                if (inputs.length && !inputs[0].label) {
                    const temp = await navigator.mediaDevices.getUserMedia({ audio: true });
                    temp.getTracks().forEach((track) => track.stop());
                    const relabeled = await navigator.mediaDevices.enumerateDevices();
                    setAudioDevices(relabeled.filter((device) => device.kind === 'audioinput'));
                } else {
                    setAudioDevices(inputs);
                }
            } catch {
                // Permission not granted yet; leave the list empty until the user tries recording.
            }
        }
        loadAudioDevices();
        navigator.mediaDevices.addEventListener('devicechange', loadAudioDevices);
        return () => navigator.mediaDevices.removeEventListener('devicechange', loadAudioDevices);
    }, []);

    useEffect(() => () => {
        clearInterval(recordingTimerRef.current);
        clearInterval(meetProgressTimerRef.current);
        clearInterval(audioMonitorTimerRef.current);
        streamRef.current?.getTracks().forEach((track) => track.stop());
        sourceStreamsRef.current.forEach((stream) => stream.getTracks().forEach((track) => track.stop()));
        audioContextRef.current?.close();
    }, []);

    const selectedMeeting = meetings.find((meeting) => meeting.id === selectedId) || null;
    const filteredMeetings = useMemo(() => meetings.filter((meeting) => (!favoritesOnly || favorites.includes(meeting.id)) && `${meeting.title || ''} ${meeting.summary || ''}`.toLowerCase().includes(query.toLowerCase())), [meetings, query, favoritesOnly, favorites]);
    const actionItems = meetings.flatMap((meeting) => (meeting.action_items || []).map((item) => ({ ...item, meetingTitle: meeting.title, meetingId: meeting.id })));
    const openActions = actionItems.filter((item) => !item.completed);

    function openMeeting(id) {
        setSelectedId(id);
        setView('detail');
    }

    function beginMeetingTitleEdit(meeting) {
        setMeetingTitleDraft(meeting.title || '');
        setEditingMeetingTitle(true);
    }

    async function saveMeetingTitle(meeting) {
        const title = meetingTitleDraft.trim();
        if (!title) {
            setNotice('Meeting name cannot be empty.');
            return;
        }
        const previousTitle = meeting.title;
        setMeetings((current) => current.map((item) => item.id === meeting.id ? { ...item, title } : item));
        setEditingMeetingTitle(false);
        try {
            await api.meetings.update(meeting.id, {
                title,
                started_at: meeting.started_at,
                ended_at: meeting.ended_at,
                duration_seconds: meeting.duration_seconds || 0,
                audio_path: meeting.audio_path || '',
                video_path: meeting.video_path || '',
            });
            setNotice('Meeting name saved.');
        } catch (error) {
            setMeetings((current) => current.map((item) => item.id === meeting.id ? { ...item, title: previousTitle } : item));
            setNotice(error instanceof Error ? `Could not save meeting name: ${error.message}` : 'Could not save meeting name.');
        }
    }

    async function deleteMeeting(meeting) {
        try {
            await api.meetings.remove(meeting.id);
            setMeetings((current) => current.filter((item) => item.id !== meeting.id));
            setSelectedId(null);
            setEditingMeetingTitle(false);
            setView('meetings');
            setNotice('Meeting deleted.');
        } catch (error) {
            setNotice(error instanceof Error ? `Could not delete meeting: ${error.message}` : 'Could not delete meeting.');
        }
    }

    async function addParticipant(meetingId, participantData) {
        if (!participantData?.name?.trim()) return;
        try {
            const newParticipant = await api.meetings.participants.create(meetingId, {
                name: participantData.name.trim(),
                email: participantData.email?.trim() || undefined,
                role: participantData.role?.trim() || 'participant',
                joined_at: participantData.joined_at || new Date().toISOString(),
            });
            setMeetings((current) => current.map((item) => {
                if (item.id !== meetingId) return item;
                const existing = item.participants || [];
                return { ...item, participants: [...existing, newParticipant] };
            }));
            setNotice(`Added participant ${participantData.name.trim()}.`);
        } catch (error) {
            setNotice(error instanceof Error ? `Could not add participant: ${error.message}` : 'Could not add participant.');
        }
    }

    async function deleteParticipant(meetingId, participantId) {
        try {
            await api.participants.remove(participantId);
            setMeetings((current) => current.map((item) => {
                if (item.id !== meetingId) return item;
                return {
                    ...item,
                    participants: (item.participants || []).filter((p) => p.id !== participantId),
                };
            }));
            setNotice('Participant removed.');
        } catch (error) {
            setNotice(error instanceof Error ? `Could not remove participant: ${error.message}` : 'Could not remove participant.');
        }
    }

    async function toggleAction(item) {
        const completed = !item.completed;
        setMeetings((current) => current.map((meeting) => meeting.id !== item.meetingId ? meeting : { ...meeting, action_items: meeting.action_items.map((action) => action.id === item.id ? { ...action, completed } : action) }));
        if (apiOnline && !String(item.id).startsWith('a-')) {
            try { await (completed ? api.actionItems.complete(item.id) : api.actionItems.incomplete(item.id)); } catch { setNotice('Could not sync that update.'); }
        }
    }

    async function renameSpeakers(meetingId, speakers) {
        setMeetings((current) => current.map((meeting) => meeting.id !== meetingId ? meeting : {
            ...meeting,
            transcript: meeting.transcript.map((segment) => {
                const speakerKey = segment.speaker_id || segment.speaker;
                return speakers[speakerKey] ? { ...segment, speaker: speakers[speakerKey] } : segment;
            }),
        }));
        if (apiOnline && !String(meetingId).startsWith('demo-')) {
            try {
                await api.transcript.renameSpeakers(meetingId, speakers);
                setNotice('Speaker names saved.');
            } catch {
                try {
                    const transcript = await api.transcript.list(meetingId);
                    setMeetings((current) => current.map((meeting) => meeting.id === meetingId ? { ...meeting, transcript } : meeting));
                } catch {
                    // Keep the optimistic state if the recovery request also fails.
                }
                setNotice('Speaker names could not be saved.');
            }
        }
    }

    async function regenerateSummary(meeting) {
        if (!meeting) return;
        setGeneratingSummary(true);
        setNotice('Regenerating AI summary...');
        try {
            await api.recordings.generateAIResults(meeting.id);
            const [meetingDetails, decisions, actionItems, participants] = await Promise.all([
                api.meetings.get(meeting.id),
                api.meetings.decisions.list(meeting.id),
                api.meetings.actionItems.list(meeting.id),
                api.meetings.participants.list(meeting.id).catch(() => []),
            ]);
            setMeetings((current) => current.map((item) => item.id === meeting.id
                ? normalizeMeeting({ ...item, ...meetingDetails, decisions, action_items: actionItems, participants })
                : item));
            setNotice('AI summary generated.');
        } catch (error) {
            setNotice(error instanceof Error ? `Could not generate AI summary: ${error.message}` : 'Could not generate AI summary.');
        }
        setGeneratingSummary(false);
    }

    async function retryTranscriptPersistence(meeting) {
        if (!meeting) return;
        setRetryingTranscriptPersistence(true);
        setNotice('Syncing transcript segments from the saved file...');
        try {
            await api.meetings.retryTranscriptPersistence(meeting.id);
            const transcript = await api.transcript.list(meeting.id);
            setMeetings((current) => current.map((item) => item.id === meeting.id
                ? normalizeMeeting({ ...item, transcript })
                : item));
            setNotice(`Transcript sync completed. ${transcript.length} segments are saved.`);
        } catch (error) {
            setNotice(error instanceof Error ? `Could not sync transcript: ${error.message}` : 'Could not sync transcript.');
        } finally {
            setRetryingTranscriptPersistence(false);
        }
    }

    async function processRecording(file) {
        if (!file) return;
        let transcriptInterval = null;
        setUploading(true);
        setImportTranscript([]);
        setNotice('Uploading recording to server...');
        try {
            const result = await api.recordings.upload(file);
            setApiOnline(true);
            const meetingId = result.meeting_id;
            setNotice('Recording uploaded. Queued for processing...');

            const refreshTranscript = async () => {
                try {
                    const transcript = await api.transcript.list(meetingId);
                    setImportTranscript(Array.isArray(transcript) ? transcript : []);
                } catch (error) {
                    console.error('Could not refresh imported transcript', error);
                }
            };
            refreshTranscript();
            transcriptInterval = window.setInterval(refreshTranscript, 5000);

            const finishMeeting = async () => {
                if (transcriptInterval) window.clearInterval(transcriptInterval);
                const [meetingDetails, transcript, decisions, actionItems, participants] = await Promise.all([
                    api.meetings.get(meetingId),
                    api.transcript.list(meetingId),
                    api.meetings.decisions.list(meetingId),
                    api.meetings.actionItems.list(meetingId),
                    api.meetings.participants.list(meetingId).catch(() => []),
                ]);
                setNotice('Meeting processing completed!');
                const meeting = normalizeMeeting({
                    ...meetingDetails,
                    transcript,
                    decisions,
                    action_items: actionItems,
                    participants,
                    title: meetingDetails.title || result.filename || file.name,
                });
                setMeetings((current) => [meeting, ...current.filter((m) => m.id !== meeting.id)]);
                openMeeting(meeting.id);
                setImportTranscript(transcript);
                setUploading(false);
            };

            const pollMeeting = () => {
                const interval = setInterval(async () => {
                    try {
                        const status = await api.meetings.progress(meetingId);
                        const step = status.current_step || 'Processing';
                        const pct = status.processing_progress ? ` (${status.processing_progress}%)` : '';
                        setNotice(`${step}${pct}...`);
                        if (status.processing_status === 'COMPLETED') {
                            clearInterval(interval);
                            await finishMeeting();
                        } else if (status.processing_status === 'FAILED') {
                            clearInterval(interval);
                            if (transcriptInterval) window.clearInterval(transcriptInterval);
                            setNotice(`Processing failed: ${status.error_message || 'Unknown error'}`);
                            setUploading(false);
                        }
                    } catch (e) {
                        console.error('Polling error', e);
                    }
                }, 2000);
            };

            if (window.EventSource) {
                let unsubscribed = false;
                const closeSource = api.meetings.subscribeProgress(
                    meetingId,
                    (progressData) => {
                        const step = progressData.current_step || 'Processing';
                        const pct = progressData.processing_progress ? ` (${progressData.processing_progress}%)` : '';
                        setNotice(`${step}${pct}...`);
                    },
                    () => {
                        unsubscribed = true;
                        finishMeeting();
                    },
                    (err) => {
                        if (!unsubscribed) {
                            unsubscribed = true;
                            pollMeeting();
                        }
                    }
                );
            } else {
                pollMeeting();
            }
        } catch (error) {
            if (transcriptInterval) window.clearInterval(transcriptInterval);
            setApiOnline(false);
            const downloadUrl = URL.createObjectURL(file);
            const link = document.createElement('a');
            link.href = downloadUrl;
            link.download = file.name;
            link.click();
            URL.revokeObjectURL(downloadUrl);
            setNotice(error instanceof Error ? `Backend upload failed, so the recording was saved locally only: ${error.message}` : 'Backend upload failed, so the recording was saved locally only.');
            setUploading(false);
        }
    }

    async function uploadRecording(event) {
        const file = event.target.files?.[0];
        await processRecording(file);
        event.target.value = '';
    }

    async function joinMeetingBot(event) {
        event.preventDefault();
        const platformNames = {
            'google-meet': 'Google Meet',
            'microsoft-teams': 'Microsoft Teams',
            zoom: 'Zoom',
        };
        const platformName = platformNames[selectedBotProvider];
        const link = ({
            'google-meet': meetUrl,
            'microsoft-teams': teamsUrl,
            zoom: zoomUrl,
        })[selectedBotProvider].trim();
        if (!link || joiningBot) return;

        const meetingId = crypto.randomUUID();
        setLiveBotMeetingId(meetingId);
        setLiveBotTranscript([]);
        setJoiningBot(true);
        setNotice(`${platformName} bot is joining and recording. This may take until the meeting ends...`);
        try {
            const result = await ({
                'google-meet': () => api.recordings.joinMeet(link, { meeting_id: meetingId }),
                'microsoft-teams': () => api.recordings.joinTeams(link, { meeting_id: meetingId }),
                zoom: () => api.recordings.joinZoom(link, { meeting_id: meetingId }),
            })[selectedBotProvider]();
            setApiOnline(true);
            setJoiningBot(false);
            setLiveBotMeetingId(null);
            setJoinBotModalOpen(false);
            if (selectedBotProvider === 'microsoft-teams') setTeamsUrl('');
            else if (selectedBotProvider === 'zoom') setZoomUrl('');
            else setMeetUrl('');
            setNotice(`${platformName} recording captured. Transcription and AI processing are queued.`);
            try {
                const meeting = normalizeMeeting(await api.meetings.get(result.meeting_id));
                setMeetings((current) => [meeting, ...current.filter((item) => item.id !== meeting.id)]);
            } catch (error) {
                console.error('Could not load newly captured meeting', error);
            }

            let lastTranscriptRefreshAt = 0;
            let lastProcessingStatus = '';
            const refreshMeetingTranscript = async () => {
                const rows = await api.transcript.list(result.meeting_id);
                const transcript = normalizeMeeting({ transcript: rows }).transcript;
                setMeetings((current) => current.map((item) => item.id === result.meeting_id
                    ? { ...item, transcript }
                    : item));
            };
            clearInterval(meetProgressTimerRef.current);
            meetProgressTimerRef.current = setInterval(async () => {
                try {
                    const status = await api.meetings.progress(result.meeting_id);
                    const step = status.current_step || 'Processing';
                    const progress = status.processing_progress ? ` (${status.processing_progress}%)` : '';
                    const refreshDue = Date.now() - lastTranscriptRefreshAt >= 10000;
                    const diarizationFinished = status.processing_status === 'SUMMARIZING' && lastProcessingStatus !== 'SUMMARIZING';
                    lastProcessingStatus = status.processing_status;
                    if (diarizationFinished || refreshDue) {
                        lastTranscriptRefreshAt = Date.now();
                        try {
                            await refreshMeetingTranscript();
                        } catch (error) {
                            console.error('Could not refresh meeting transcript during processing', error);
                        }
                    }
                    if (status.processing_status === 'FAILED') {
                        clearInterval(meetProgressTimerRef.current);
                        try {
                            await refreshMeetingTranscript();
                        } catch (error) {
                            console.error('Could not load transcript after processing failed', error);
                        }
                        setNotice(`Meeting processing failed: ${status.error_message || 'Unknown error'}`);
                    } else if (status.processing_status === 'COMPLETED') {
                        clearInterval(meetProgressTimerRef.current);
                        const [details, transcript, decisions, actionItems, participants] = await Promise.all([
                            api.meetings.get(result.meeting_id),
                            api.transcript.list(result.meeting_id),
                            api.meetings.decisions.list(result.meeting_id),
                            api.meetings.actionItems.list(result.meeting_id),
                            api.meetings.participants.list(result.meeting_id).catch(() => []),
                        ]);
                        const completedMeeting = normalizeMeeting({
                            ...details,
                            transcript,
                            decisions,
                            action_items: actionItems,
                            participants,
                        });
                        setMeetings((current) => [completedMeeting, ...current.filter((item) => item.id !== completedMeeting.id)]);
                        setNotice('Meeting transcription and AI results are ready.');
                    } else {
                        setNotice(`${step}${progress}...`);
                    }
                } catch (error) {
                    console.error('Meet processing status check failed', error);
                }
            }, 2000);
        } catch (error) {
            setJoiningBot(false);
            setLiveBotMeetingId(null);
            setNotice(error instanceof Error ? `Could not record ${platformName}: ${error.message}` : `Could not record ${platformName}.`);
        }
    }

    function saveMicrophoneDevice(deviceId) {
        setMicrophoneDeviceId(deviceId);
        if (deviceId) localStorage.setItem('afterword.microphoneDeviceId', deviceId);
        else localStorage.removeItem('afterword.microphoneDeviceId');
    }

    async function startRecording() {
        if (!navigator.mediaDevices?.getDisplayMedia || !window.MediaRecorder) {
            setNotice('This desktop environment does not support Google Meet audio capture.');
            return;
        }
        let microphoneStream = null;
        let microphoneUnavailable = false;
        try {
            // Request the mic FIRST, before Meet's tab is captured for sharing.
            // This avoids racing Meet for exclusive device access on Windows/driver setups
            // that lock the mic once a second consumer tries to open it mid-call.
            // If a virtual loopback device (VB-Cable/BlackHole) has been selected in
            // Settings, echoCancellation is disabled since there's no real acoustic
            // echo for the browser to cancel on a virtual device, and forcing it on
            // can distort or mute the signal.
            const selectedLabel = audioDevices.find((d) => d.deviceId === microphoneDeviceId)?.label;
            const usingVirtualDevice = isLikelyVirtualDevice(selectedLabel);
            try {
                microphoneStream = await navigator.mediaDevices.getUserMedia({
                    audio: {
                        ...(microphoneDeviceId ? { deviceId: { exact: microphoneDeviceId } } : {}),
                        echoCancellation: !usingVirtualDevice,
                        noiseSuppression: true,
                        autoGainControl: true,
                    },
                });
            } catch (error) {
                microphoneUnavailable = true;
                console.error('Mic getUserMedia failed:', error.name, error.message);
                setNotice(`Microphone unavailable: ${error.name || 'unknown error'} — ${error.message || 'device in use'}. You will need to release it from Meet or another app before recording your own voice.`);
            }

            setNotice(microphoneStream ? 'Microphone ready. Now select the Google Meet browser tab and enable Share audio.' : 'Select the Google Meet browser tab and enable Share audio. Tab sharing is required for Meet audio.');
            const displayStream = await navigator.mediaDevices.getDisplayMedia({
                video: { displaySurface: 'browser' },
                audio: { suppressLocalAudioPlayback: false },
                preferCurrentTab: false,
                selfBrowserSurface: 'exclude',
                surfaceSwitching: 'include',
                systemAudio: 'include',
            });
            const audioTracks = displayStream.getAudioTracks();
            if (!audioTracks.length) {
                displayStream.getTracks().forEach((track) => track.stop());
                microphoneStream?.getTracks().forEach((track) => track.stop());
                throw new Error('No Meet audio was shared. Select the Meet tab/window and enable Share audio.');
            }
            displayStream.getVideoTracks().forEach((track) => track.stop());

            sourceStreamsRef.current = microphoneStream ? [displayStream, microphoneStream] : [displayStream];
            audioSignalDetectedRef.current = false;

            const AudioContextClass = window.AudioContext || window.webkitAudioContext;
            if (!AudioContextClass) throw new Error('This desktop environment cannot mix Meet audio and microphone audio.');
            const audioContext = new AudioContextClass();
            const destination = audioContext.createMediaStreamDestination();
            const analyser = audioContext.createAnalyser();
            analyser.fftSize = 512;

            const meetSource = audioContext.createMediaStreamSource(new MediaStream(displayStream.getAudioTracks()));
            meetSource.connect(destination);
            meetSource.connect(analyser);

            if (microphoneStream) {
                const microphoneSource = audioContext.createMediaStreamSource(microphoneStream);
                microphoneSource.connect(destination);
                microphoneSource.connect(analyser);
            }

            const silentOutput = audioContext.createGain();
            silentOutput.gain.value = 0;
            analyser.connect(silentOutput);
            silentOutput.connect(audioContext.destination);
            await audioContext.resume();
            audioContextRef.current = audioContext;

            const stream = destination.stream;
            const samples = new Uint8Array(analyser.fftSize);
            audioMonitorTimerRef.current = setInterval(() => {
                analyser.getByteTimeDomainData(samples);
                let peak = 0;
                for (const sample of samples) peak = Math.max(peak, Math.abs(sample - 128));
                if (peak > 2) audioSignalDetectedRef.current = true;
            }, 250);

            const mimeType = ['audio/webm;codecs=opus', 'audio/webm', 'audio/ogg'].find((type) => MediaRecorder.isTypeSupported(type));
            const recorder = new MediaRecorder(stream, mimeType ? { mimeType } : undefined);
            recordingChunksRef.current = [];
            streamRef.current = stream;
            recorderRef.current = recorder;
            recorder.ondataavailable = (event) => {
                if (event.data.size) recordingChunksRef.current.push(event.data);
            };
            recorder.onstop = async () => {
                const blob = new Blob(recordingChunksRef.current, { type: recorder.mimeType || 'audio/webm' });
                stream.getTracks().forEach((track) => track.stop());
                sourceStreamsRef.current.forEach((source) => source.getTracks().forEach((track) => track.stop()));
                sourceStreamsRef.current = [];
                clearInterval(audioMonitorTimerRef.current);
                const hadAudioSignal = audioSignalDetectedRef.current;
                await audioContextRef.current?.close();
                audioContextRef.current = null;
                streamRef.current = null;
                recorderRef.current = null;
                clearInterval(recordingTimerRef.current);
                setRecording(false);
                setRecordingSeconds(0);
                if (blob.size < 1000 || !hadAudioSignal) {
                    setNotice(microphoneUnavailable ? 'Your microphone is in use by another app, and no remote participant audio was detected either. Release the mic and confirm Share audio is enabled.' : 'No audio signal was detected. Confirm Meet is playing audio and microphone access was allowed.');
                    return;
                }
                await processRecording(new File([blob], `meeting-${new Date().toISOString().replace(/[:.]/g, '-')}.webm`, { type: blob.type }));
            };
            recorder.start(1000);
            setRecordingSeconds(0);
            setRecording(true);
            recordingTimerRef.current = setInterval(() => setRecordingSeconds((seconds) => seconds + 1), 1000);
            setNotice(microphoneStream ? 'Recording Meet audio and your microphone. You can switch apps now; return here to stop.' : 'Recording Meet audio only. Your microphone is in use by another app.');
        } catch (error) {
            clearInterval(audioMonitorTimerRef.current);
            sourceStreamsRef.current.forEach((source) => source.getTracks().forEach((track) => track.stop()));
            sourceStreamsRef.current = [];
            microphoneStream?.getTracks().forEach((track) => track.stop());
            setNotice(error instanceof Error ? `Recording could not start: ${error.message}` : 'Recording could not start. Check microphone permissions.');
        }
    }

    function stopRecording() {
        if (recorderRef.current?.state === 'recording') recorderRef.current.stop();
    }

    function toggleRecording() {
        if (recording) stopRecording();
        else startRecording();
    }

    function saveApiBaseUrl(value) {
        const nextUrl = value.trim().replace(/\/$/, '') || getApiBaseUrl();
        localStorage.setItem('afterword.apiBaseUrl', nextUrl);
        setApiBaseUrl(nextUrl);
        setApiOnline(false);
        api.health().then(() => setApiOnline(true)).catch(() => setNotice(`Backend unavailable at ${nextUrl}.`));
    }

    function saveWorkspaceName(value) {
        const nextName = value.trim();
        if (nextName) localStorage.setItem('afterword.workspaceName', nextName);
        else localStorage.removeItem('afterword.workspaceName');
        setWorkspaceName(nextName);
    }

    return (
        <div className="app-shell">
            <aside className="sidebar">
                <div className="brand"><span className="brand-mark">A</span><span>Afterword</span></div>
                <div className="workspace-label">Workspace</div>
                <nav aria-label="Workspace navigation">{navItems.map((item) => <button className={`nav-item ${view === item.id || (view === 'detail' && item.id === 'meetings') ? 'active' : ''}`} key={item.id} onClick={() => setView(item.id)} title={item.label} aria-current={view === item.id || (view === 'detail' && item.id === 'meetings') ? 'page' : undefined}><span className="nav-glyph"><Icon name={item.icon} size={18} /></span><span className="nav-label">{item.label}</span>{item.id === 'actions' && openActions.length > 0 && <span className="nav-count">{openActions.length}</span>}</button>)}</nav>
                <div className="sidebar-bottom">
                    <div className="status-line">
                        <span className={`status-dot ${apiOnline ? 'online' : ''}`}></span>
                        {apiOnline ? 'Service connected' : 'Backend unavailable'}
                    </div>
                    <div className="profile">
                        <span>{(user?.name || workspaceName) ? (user?.name || workspaceName).slice(0, 2).toUpperCase() : 'LW'}</span>
                        <div>
                            <strong title={user?.name || workspaceName || 'Local workspace'}>
                                {user?.name || workspaceName || 'Local workspace'}
                            </strong>
                            <small title={user?.email || (workspaceName ? 'Local profile' : 'No account required')}>
                                {user?.email || (workspaceName ? 'Local profile' : 'No account required')}
                            </small>
                        </div>
                        <button className="logout-button" onClick={logout} title="Log out">Log out</button>
                    </div>
                </div>
            </aside>
            <main className="main-content">
                <header className="topbar">
                    <div className="breadcrumbs">{user.organization ? user.organization : 'Local workspace'} <span>/</span> {view === 'detail' ? selectedMeeting?.title : view === 'overview' ? 'Home' : view === 'assistant' ? 'Meeting assistant' : view === 'actions' ? 'Action items' : view === 'settings' ? 'Settings' : 'Conversations'}</div>
                    <div className="topbar-actions">
                        <OriginMenu label="New" items={[{ label: recording ? 'Stop recording' : 'Record meeting', action: toggleRecording }, { label: 'Import recording', action: () => fileInput.current?.click() }, { label: 'Invite notetaker', action: () => setJoinBotModalOpen(true) }]} />
                        <span className="theme-switch"><Icon name={theme === 'dark' ? 'moon' : 'sun'} size={16} /><MotionToggle checked={theme === 'dark'} onChange={toggleTheme} label="Dark mode" /></span>
                        <button className="icon-button" aria-label="Search conversations" onClick={() => { setView('meetings'); setSearchFocus(value => value + 1); }}>
                            <Icon name="search" size={16} />
                        </button>
                    </div>
                </header>
                {notice && <div className="notice" role="status" aria-live="polite"><span className="notice-message">{notice}</span><button onClick={() => setNotice('')}>Dismiss</button></div>}
                <div className="page-wrap">
                    {view === 'overview' && <SkeletonHandoff loading={loadingMeetings}><Overview meetings={meetings} openActions={openActions} onOpenMeeting={openMeeting} onViewMeetings={() => setView('meetings')} onUpload={() => fileInput.current?.click()} onRecord={toggleRecording} onJoinWithBot={() => setJoinBotModalOpen(true)} recording={recording} recordingSeconds={recordingSeconds} workspaceName={user?.name || workspaceName} /></SkeletonHandoff>}
                    {view === 'meetings' && <SkeletonHandoff loading={loadingMeetings}><MeetingLibrary meetings={filteredMeetings} query={query} setQuery={setQuery} focusSearch={searchFocus} favoritesOnly={favoritesOnly} onFavoritesOnly={() => setFavoritesOnly(!favoritesOnly)} onOpenMeeting={openMeeting} onUpload={() => fileInput.current?.click()} onRecord={toggleRecording} onJoinWithBot={() => setJoinBotModalOpen(true)} recording={recording} recordingSeconds={recordingSeconds} onRefresh={loadMeetingsFromDatabase} /></SkeletonHandoff>}
                    {view === 'actions' && <ActionView items={actionItems} onToggle={toggleAction} onOpenMeeting={openMeeting} />}
                    {view === 'assistant' && <MeetingAssistant onOpenMeeting={openMeeting} />}
                    {view === 'settings' && <Settings apiBaseUrl={apiBaseUrl} apiOnline={apiOnline} workspaceName={workspaceName} onSaveApiBaseUrl={saveApiBaseUrl} onSaveWorkspaceName={saveWorkspaceName} audioDevices={audioDevices} microphoneDeviceId={microphoneDeviceId} onSaveMicrophoneDevice={saveMicrophoneDevice} theme={theme} onSaveTheme={setTheme} />}
                    {view === 'detail' && selectedMeeting && <>
                        <MeetingDetail
                            meeting={selectedMeeting}
                            favorite={favorites.includes(selectedMeeting.id)}
                            onFavorite={() => toggleFavorite(selectedMeeting.id)}
                            onBack={() => setView('meetings')}
                            onToggle={toggleAction}
                            editingTitle={editingMeetingTitle}
                            titleDraft={meetingTitleDraft}
                            onBeginTitleEdit={() => beginMeetingTitleEdit(selectedMeeting)}
                            onTitleDraftChange={setMeetingTitleDraft}
                            onSaveTitle={() => saveMeetingTitle(selectedMeeting)}
                            onCancelTitleEdit={() => setEditingMeetingTitle(false)}
                            onGenerateSummary={() => regenerateSummary(selectedMeeting)}
                            generatingSummary={generatingSummary}
                            onRetryTranscriptPersistence={() => retryTranscriptPersistence(selectedMeeting)}
                            retryingTranscriptPersistence={retryingTranscriptPersistence}
                            onDelete={() => deleteMeeting(selectedMeeting)}
                            onAddParticipant={addParticipant}
                            onDeleteParticipant={deleteParticipant}
                            onRenameSpeakers={renameSpeakers}
                        />
                    </>}
                </div>
                <input ref={fileInput} type="file" accept="audio/*,video/*,.webm,.mp4" hidden onChange={uploadRecording} />
                {uploading && <section className="processing import-processing" aria-live="polite">
                    <div className="import-processing-heading"><span className="spinner"></span><div><strong>Analyzing your recording</strong><small>Transcript segments appear as audio chunks finish processing</small></div></div>
                    <div className="import-live-transcript">
                        {importTranscript.length ? importTranscript.map((segment, index) => {
                            const speaker = segment.speaker && segment.speaker !== 'SPEAKER_PENDING'
                                ? segment.speaker
                                : 'Speaker identification pending';
                            const start = Number(segment.start ?? segment.start_time ?? 0);
                            return <article className="import-live-line" key={segment.id || `${start}-${index}`}>
                                <time>{formatTime(start)}</time><div><strong>{speaker}</strong><p>{segment.text}</p></div>
                            </article>;
                        }) : <p className="import-live-empty">Waiting for the first transcript chunk…</p>}
                    </div>
                </section>}
                {joinBotModalOpen && <JoinBotModal
                    meetUrl={meetUrl}
                    onMeetUrlChange={setMeetUrl}
                    teamsUrl={teamsUrl}
                    onTeamsUrlChange={setTeamsUrl}
                    zoomUrl={zoomUrl}
                    onZoomUrlChange={setZoomUrl}
                    onClose={() => {
                        if (!joiningBot) setJoinBotModalOpen(false);
                    }}
                    onJoin={joinMeetingBot}
                    joining={joiningBot}
                    selectedProvider={selectedBotProvider}
                    onSelectProvider={setSelectedBotProvider}
                    liveTranscript={liveBotTranscript}
                    liveMeetingId={liveBotMeetingId}
                />}
            </main>
        </div>
    )
}

function PageIntro({ eyebrow, title, subtitle, children }) { return <div className="page-intro"><div><div className="eyebrow">{eyebrow}</div><h1>{title}</h1>{subtitle && <p className="page-intro-subtitle">{subtitle}</p>}</div>{children}</div>; }

function RecordingButton({ onRecord, recording, recordingSeconds }) {
    return <button className={`record-button ${recording ? 'is-recording' : ''}`} onClick={onRecord} aria-label={recording ? 'Stop recording' : 'Start recording'}>
        <span className="record-dot"></span>{recording ? `Stop ${formatTime(recordingSeconds)}` : 'Record audio'}
    </button>;
}

function Overview({ meetings, openActions, onOpenMeeting, onViewMeetings, onUpload, onRecord, onJoinWithBot, recording, recordingSeconds, workspaceName }) {
    const totalMinutes = Math.round(meetings.reduce((sum, meeting) => sum + (meeting.duration_seconds || 0), 0) / 60);
    return <>
        <PageIntro eyebrow={formatTodayDate()} title={workspaceName ? `${getGreeting()}, ${workspaceName.split(' ')[0]}` : getGreeting()} subtitle="Your conversations, decisions, and next steps in one place.">
            {meetings.length > 0 && <div className="intro-actions">
                <RecordingButton onRecord={onRecord} recording={recording} recordingSeconds={recordingSeconds} />
                <JoinBotButton onClick={onJoinWithBot} />
                <MagneticButton className="primary-button" onClick={onUpload}><Icon name="plus" size={14} /> Import</MagneticButton>
            </div>}
        </PageIntro>
        <div className="stats-row">
            <div className="stat-card"><span className="stat-icon"><Icon name="meetings" size={17} /></span><div><strong>{meetings.length}</strong><span>Conversations</span><small>Across your workspace</small></div></div>
            <div className="stat-card"><span className="stat-icon"><Icon name="mic" size={17} /></span><div><strong>{totalMinutes}</strong><span>Minutes captured</span><small>Total recorded time</small></div></div>
            <div className="stat-card"><span className="stat-icon"><Icon name="actions" size={17} /></span><div><strong>{openActions.length}</strong><span>Open action items</span><small>Follow-ups to keep moving</small></div></div>
        </div>
        {meetings.length > 0 ? <>
            <div className="section-heading">
                <h2>Recent conversations</h2>
                <button className="text-button" onClick={onViewMeetings}>View all <Icon name="chevron" size={13} /></button>
            </div>
            <div className="meeting-grid">{meetings.slice(0, 6).map((meeting) => <MeetingCard key={meeting.id} meeting={meeting} onClick={() => onOpenMeeting(meeting.id)} />)}</div>
        </> : <section className="empty-dashboard">
            <div className="empty-dashboard-art" aria-hidden="true">
                <span className="empty-art-orbit orbit-one"></span><span className="empty-art-orbit orbit-two"></span>
                <span className="empty-mic"><Icon name="mic" size={26} /></span>
                <span className="empty-wave wave-one"></span><span className="empty-wave wave-two"></span><span className="empty-wave wave-three"></span><span className="empty-wave wave-four"></span><span className="empty-wave wave-five"></span>
            </div>
            <div className="empty-dashboard-copy">
                <h2>No conversations yet</h2>
                <p>Record a conversation or invite your notetaker. You’ll find the transcript, decisions, and follow-ups here afterward.</p>
                <div className="empty-dashboard-actions">
                    <RecordingButton onRecord={onRecord} recording={recording} recordingSeconds={recordingSeconds} />
                    <JoinBotButton onClick={onJoinWithBot} />
                    <button className="empty-import-button" onClick={onUpload}><Icon name="export" size={15} /> Import a recording</button>
                </div>
            </div>
        </section>}
        {meetings.length > 0 && <section className="lower-grid">
            <div className="panel">
                <div className="panel-heading">
                    <h3>Open action items</h3>
                    <span className="count-badge">{openActions.length}</span>
                </div>
                {openActions.slice(0, 5).map((item) => <ActionRow key={item.id} item={item} />)}
                {!openActions.length && <div className="empty-state">You are all caught up.</div>}
            </div>
        </section>}
    </>;
}

function MeetingCard({ meeting, onClick }) {
    const participantCount = meeting.participants?.length || 0;
    const summaryReady = Boolean(meeting.summary);
    return <button className="meeting-card" onClick={onClick}>
        <div className="card-top">
            <span>{formatMeetingDate(meeting)}</span>
            <span className="card-top-meta">
                {participantCount > 0 && (
                    <span className="card-participant-badge">
                        <Icon name="people" size={12} /> {participantCount}
                    </span>
                )}
                <span>{formatDuration(meeting.duration_seconds)}</span>
            </span>
        </div>
        <span className={`meeting-status ${summaryReady ? 'is-ready' : ''}`}>{summaryReady ? 'Summary ready' : meeting.transcript?.length ? 'Transcript ready' : 'Ready to review'}</span>
        <h3>{meeting.title}</h3>
        <p>{getSummaryExcerpt(meeting.summary) || 'No summary yet. Open to review the transcript.'}</p>
        <div className="card-footer">
            <span>{meeting.transcript?.length ? `${meeting.transcript.length} segments` : 'Ready to review'}</span>
            <span className="row-arrow"><Icon name="chevron" size={16} /></span>
        </div>
    </button>;
}

function MeetingLibrary({ meetings, query, setQuery, focusSearch, favoritesOnly, onFavoritesOnly, onOpenMeeting, onUpload, onRecord, onJoinWithBot, recording, recordingSeconds, onRefresh }) {
    return <>
        <PageIntro eyebrow="Library" title="Conversations">
            <div className="intro-actions">
                <RecordingButton onRecord={onRecord} recording={recording} recordingSeconds={recordingSeconds} />
                <JoinBotButton onClick={onJoinWithBot} />
                <MagneticButton className="primary-button" onClick={onUpload}><Icon name="plus" size={14} /> Import</MagneticButton>
            </div>
        </PageIntro>
        <div className="library-toolbar">
            <ExpandSearch value={query} onChange={setQuery} focusRequest={focusSearch} />
            <div className="library-tools">
                <span className="result-count">{meetings.length} conversations</span>
                <button className="text-button" aria-pressed={favoritesOnly} onClick={onFavoritesOnly}>{favoritesOnly ? 'Show all' : 'Favorites'}</button>
                <button className="refresh-button" onClick={onRefresh}>Refresh</button>
            </div>
        </div>
        <div className="library-list">
            {meetings.map((meeting) => (
                <button className="library-row" key={meeting.id} onClick={() => onOpenMeeting(meeting.id)}>
                    <span className="row-date">{formatMeetingDate(meeting)}</span>
                    <span className="row-title">
                        <strong title={meeting.title}>{getLibraryTitle(meeting)}</strong>
                        <small className="row-summary">{getSummaryExcerpt(meeting.summary) || 'No summary available yet.'}</small>
                        {getLibraryTitle(meeting) !== meeting.title && <small className="row-source" title={meeting.title}>Source: {meeting.title}</small>}
                    </span>
                    <span className="row-duration">
                        <strong>{formatDuration(meeting.duration_seconds)}</strong>
                        {meeting.participants?.length > 0 && (
                            <small className="row-participants-count"><Icon name="people" size={12} />{meeting.participants.length} attendee{meeting.participants.length === 1 ? '' : 's'}</small>
                        )}
                    </span>
                    <span className="row-arrow"><Icon name="chevron" size={16} /></span>
                </button>
            ))}
        </div>
        {!meetings.length && <section className="library-empty-state">
            <div className="library-empty-icon"><Icon name={query ? 'search' : 'meetings'} size={22} /></div>
            {query ? <>
                <h2>No conversations found</h2>
                <p>Try a different search, or clear the current filter.</p>
                <button className="empty-import-button" onClick={() => setQuery('')}>Clear search</button>
            </> : <>
                <h2>Your library is ready</h2>
                <p>Record a conversation, invite your notetaker, or bring in a recording to get started.</p>
                <div className="empty-dashboard-actions">
                    <RecordingButton onRecord={onRecord} recording={recording} recordingSeconds={recordingSeconds} />
                    <JoinBotButton onClick={onJoinWithBot} />
                    <button className="empty-import-button" onClick={onUpload}><Icon name="export" size={15} /> Import a recording</button>
                </div>
            </>}
        </section>}
    </>;
}

function JoinBotModal({ meetUrl, onMeetUrlChange, teamsUrl, onTeamsUrlChange, zoomUrl, onZoomUrlChange, onClose, onJoin, joining, selectedProvider, onSelectProvider, liveTranscript = [], liveMeetingId }) {
    function handleKeyDown(event) {
        if (event.key === 'Escape' && !joining) onClose();
    }

    return <div className="bot-modal-backdrop" onMouseDown={(event) => {
        if (event.target === event.currentTarget && !joining) onClose();
    }}>
        <section className="bot-modal" role="dialog" aria-modal="true" aria-labelledby="join-bot-title" onKeyDown={handleKeyDown}>
            <button className="bot-modal-close" type="button" onClick={onClose} disabled={joining} aria-label="Close dialog"><Icon name="close" size={16} /></button>
            <div className="eyebrow">Notetaker</div>
            <h2 id="join-bot-title">Invite a notetaker</h2>
            <p className="bot-modal-description">Choose a platform and send a notetaker to join and capture the conversation.</p>
            <div className="bot-provider-list" aria-label="Choose a meeting platform">
                <button className={`bot-provider ${selectedProvider === 'google-meet' ? 'selected' : ''}`} type="button" onClick={() => onSelectProvider('google-meet')} disabled={joining}>
                    <span className="bot-provider-icon meet-icon">M</span>
                    <span className="bot-provider-copy"><strong>Google Meet</strong><small>Join and record with the Meet bot</small></span>
                    <span className="bot-provider-state">{selectedProvider === 'google-meet' ? 'Selected' : 'Available'}</span>
                </button>
                <button className={`bot-provider ${selectedProvider === 'microsoft-teams' ? 'selected' : ''}`} type="button" onClick={() => onSelectProvider('microsoft-teams')} disabled={joining}>
                    <span className="bot-provider-icon teams-icon">T</span>
                    <span className="bot-provider-copy"><strong>Microsoft Teams</strong><small>Join and record with the Teams bot</small></span>
                    <span className="bot-provider-state">{selectedProvider === 'microsoft-teams' ? 'Selected' : 'Available'}</span>
                </button>
                <button className={`bot-provider ${selectedProvider === 'zoom' ? 'selected' : ''}`} type="button" onClick={() => onSelectProvider('zoom')} disabled={joining}>
                    <span className="bot-provider-icon zoom-icon">Z</span>
                    <span className="bot-provider-copy"><strong>Zoom</strong><small>Join and record with the Zoom bot</small></span>
                    <span className="bot-provider-state">{selectedProvider === 'zoom' ? 'Selected' : 'Available'}</span>
                </button>
            </div>
            {selectedProvider === 'google-meet' && <form className="bot-join-form" onSubmit={onJoin}>
                <label htmlFor="meet-url">Google Meet link</label>
                <input id="meet-url" type="url" value={meetUrl} onChange={(event) => onMeetUrlChange(event.target.value)} placeholder="https://meet.google.com/abc-defg-hij" required disabled={joining} autoFocus />
                <button className="primary-button" type="submit" disabled={joining}>{joining ? 'Joining and recording…' : 'Join and record'}</button>
            </form>}
            {selectedProvider === 'microsoft-teams' && <form className="bot-join-form" onSubmit={onJoin}>
                <label htmlFor="teams-url">Microsoft Teams link</label>
                <input id="teams-url" type="url" value={teamsUrl} onChange={(event) => onTeamsUrlChange(event.target.value)} placeholder="https://teams.microsoft.com/l/meetup-join/…" required disabled={joining} autoFocus />
                <button className="primary-button" type="submit" disabled={joining}>{joining ? 'Joining and recording…' : 'Join and record'}</button>
            </form>}
            {selectedProvider === 'zoom' && <form className="bot-join-form" onSubmit={onJoin}>
                <label htmlFor="zoom-url">Zoom meeting link</label>
                <input id="zoom-url" type="url" value={zoomUrl} onChange={(event) => onZoomUrlChange(event.target.value)} placeholder="https://zoom.us/j/123456789" required disabled={joining} autoFocus />
                <button className="primary-button" type="submit" disabled={joining}>{joining ? 'Joining and recording…' : 'Join and record'}</button>
            </form>}
            {joining && <>
                <p className="bot-modal-wait">The bot is working. Transcript segments appear here as each audio chunk finishes processing.</p>
                <section className="bot-live-transcript" aria-live="polite" aria-label="Live meeting transcript">
                    <div className="bot-live-transcript-heading">
                        <strong>Live transcript</strong>
                        <span>{liveTranscript.length ? `${liveTranscript.length} segments` : 'Waiting for first chunk'}</span>
                    </div>
                    {liveTranscript.length ? <div className="bot-live-transcript-list">
                        {liveTranscript.map((segment, index) => {
                            const speaker = segment.speaker && segment.speaker !== 'SPEAKER_PENDING'
                                ? segment.speaker
                                : 'Speaker identification pending';
                            const start = Number(segment.start ?? segment.start_time ?? 0);
                            return <article className="bot-live-transcript-line" key={segment.id || `${start}-${index}`}>
                                <time>{formatTime(start)}</time>
                                <div><strong>{speaker}</strong><p>{segment.text}</p></div>
                            </article>;
                        })}
                    </div> : <p className="bot-live-transcript-empty">{liveMeetingId ? 'Transcription begins when the first audio chunk is ready.' : 'Connecting to the meeting…'}</p>}
                </section>
            </>}
        </section>
    </div>;
}

function ActionRow({ item, onToggle }) {
    return <div className="action-row">
        <button className={`checkbox ${item.completed ? 'checked' : ''}`} onClick={() => onToggle(item)} aria-label={item.completed ? 'Mark incomplete' : 'Mark complete'}>
            {item.completed ? <Icon name="check" size={12} /> : null}
        </button>
        <div>
            <strong className={item.completed ? 'completed-text' : ''}>{item.task}</strong>
            <small>{item.assignee || 'Unassigned'} · {item.meetingTitle || 'Meeting'}</small>
        </div>
    </div>;
}

function ActionView({ items, onToggle, onOpenMeeting }) {
    const openCount = items.filter((item) => !item.completed).length;
    return <>
        <PageIntro eyebrow="Follow-up" title="Action items">
            <span className="subtle-label">{openCount} open</span>
        </PageIntro>
        <div className="action-layout">
            <div className="panel actions-panel">
                <div className="panel-heading">
                    <h3>All items</h3>
                </div>
                {items.map((item) => (
                    <div className="action-row clickable" key={item.id} onClick={() => onOpenMeeting(item.meetingId)}>
                        <button className={`checkbox ${item.completed ? 'checked' : ''}`} onClick={(event) => { event.stopPropagation(); onToggle(item); }} aria-label={item.completed ? 'Mark incomplete' : 'Mark complete'}>
                            {item.completed ? <Icon name="check" size={12} /> : null}
                        </button>
                        <div>
                            <strong className={item.completed ? 'completed-text' : ''}>{item.task}</strong>
                            <small>{item.assignee || 'Unassigned'} · {item.meetingTitle}</small>
                        </div>
                        <span className="row-arrow"><Icon name="chevron" size={16} /></span>
                    </div>
                ))}
                {!items.length && <div className="empty-state">No action items yet.</div>}
            </div>
        </div>
    </>;
}

function SpeakerEditor({ meeting, onSave }) {
    const speakers = [...new Map((meeting.transcript || []).map((segment) => {
        const id = segment.speaker_id || segment.speaker;
        return [id, { id, label: segment.speaker || id }];
    })).values()];
    const [draft, setDraft] = useState({});
    useEffect(() => {
        setDraft(Object.fromEntries(speakers.map((speaker) => [speaker.id, speaker.label])));
    }, [meeting.id, meeting.transcript]);

    const participants = meeting.participants || [];

    function handleParticipantSelect(speakerId, participantName) {
        if (!participantName) return;
        setDraft((current) => ({ ...current, [speakerId]: participantName }));
    }

    if (!speakers.length) return null;
    return (
        <section className="panel speaker-panel">
            <div className="panel-heading">
                <h3>Speakers</h3>
                <span className="subtle-label">Assign names to voices</span>
            </div>
            <p className="settings-copy">
                {participants.length > 0
                    ? 'Pick a participant or type a custom name. Internal speaker IDs stay the same.'
                    : 'Type a display name for each voice. Internal speaker IDs stay the same.'}
            </p>
            {speakers.map((speaker) => (
                <div className="speaker-field" key={speaker.id}>
                    <span className="speaker-id-label">{speaker.id}</span>
                    <div className="speaker-assign-controls">
                        {participants.length > 0 && (
                            <select
                                className="speaker-participant-select"
                                value={participants.find((p) => p.name === draft[speaker.id])?.name || ''}
                                onChange={(e) => handleParticipantSelect(speaker.id, e.target.value)}
                            >
                                <option value="">— Assign participant —</option>
                                {participants.map((p) => (
                                    <option key={p.id || p.name} value={p.name}>
                                        {p.name}{p.role ? ` (${p.role})` : ''}
                                    </option>
                                ))}
                            </select>
                        )}
                        <input
                            className="speaker-name-input"
                            value={draft[speaker.id] || ''}
                            placeholder="Custom name…"
                            onChange={(event) => setDraft((current) => ({ ...current, [speaker.id]: event.target.value }))}
                        />
                    </div>
                </div>
            ))}
            <button
                className="primary-button"
                onClick={() => onSave(meeting.id, Object.fromEntries(Object.entries(draft).map(([id, name]) => [id, name.trim() || id])))}
            >
                Save speaker names
            </button>
        </section>
    );
}

function MeetingAudio({ meeting }) {
    const audioRef = useRef(null);
    const [currentTime, setCurrentTime] = useState(0);
    const [duration, setDuration] = useState(0);
    const [isPlaying, setIsPlaying] = useState(false);
    const [playbackRate, setPlaybackRate] = useState(1);

    useEffect(() => {
        const audio = audioRef.current;
        if (!audio) return undefined;
        const syncTime = () => setCurrentTime(audio.currentTime || 0);
        const syncDuration = () => setDuration(Number.isFinite(audio.duration) ? audio.duration : 0);
        const syncPlayState = () => setIsPlaying(!audio.paused);
        audio.addEventListener('timeupdate', syncTime);
        audio.addEventListener('loadedmetadata', syncDuration);
        audio.addEventListener('durationchange', syncDuration);
        audio.addEventListener('play', syncPlayState);
        audio.addEventListener('pause', syncPlayState);
        audio.addEventListener('ended', syncPlayState);
        function handleTimestampClick(event) {
            const timestamp = event.target.closest('.timestamp');
            if (!timestamp) return;
            const parts = timestamp.textContent.trim().split(':').map(Number);
            const seconds = parts.length === 2 ? parts[0] * 60 + parts[1] : 0;
            audio.currentTime = seconds;
            audio.play().catch(() => { });
        }
        document.addEventListener('click', handleTimestampClick);
        return () => {
            document.removeEventListener('click', handleTimestampClick);
            audio.removeEventListener('timeupdate', syncTime);
            audio.removeEventListener('loadedmetadata', syncDuration);
            audio.removeEventListener('durationchange', syncDuration);
            audio.removeEventListener('play', syncPlayState);
            audio.removeEventListener('pause', syncPlayState);
            audio.removeEventListener('ended', syncPlayState);
        };
    }, [meeting.id]);

    function togglePlayback() {
        const audio = audioRef.current;
        if (!audio) return;
        if (audio.paused) audio.play().catch(() => { });
        else audio.pause();
    }

    function skip(seconds) {
        if (audioRef.current) audioRef.current.currentTime = Math.max(0, Math.min(duration || 0, audioRef.current.currentTime + seconds));
    }

    function changePlaybackRate() {
        const rates = [1, 1.25, 1.5, 2];
        const nextRate = rates[(rates.indexOf(playbackRate) + 1) % rates.length];
        setPlaybackRate(nextRate);
        if (audioRef.current) audioRef.current.playbackRate = nextRate;
    }

    return <section className="audio-player" aria-label="Meeting audio playback">
        <audio ref={audioRef} preload="metadata" src={getMeetingAudioUrl(meeting.id)} />
        <div className="audio-player-controls">
            <button className="audio-skip-button" type="button" onClick={() => skip(-10)} aria-label="Back 10 seconds" title="Back 10 seconds"><Icon name="rewind" size={18} /><span>10</span></button>
            <button className="audio-play-button" type="button" onClick={togglePlayback} aria-label={isPlaying ? 'Pause recording' : 'Play recording'} title={isPlaying ? 'Pause' : 'Play'}><Icon name={isPlaying ? 'pause' : 'play'} size={18} /></button>
            <button className="audio-skip-button" type="button" onClick={() => skip(10)} aria-label="Forward 10 seconds" title="Forward 10 seconds"><Icon name="forward" size={18} /><span>10</span></button>
        </div>
        <div className="audio-timeline">
            <div className="audio-time-labels"><span>{formatTime(currentTime)}</span><span>{duration ? formatTime(duration) : '--:--'}</span></div>
            <VelocitySeek value={Math.min(currentTime, duration || 0)} max={duration} label={formatTime(currentTime)} progress={`${duration ? (currentTime / duration) * 100 : 0}%`}
                onChange={event => { const time = Number(event.target.value); if (audioRef.current) audioRef.current.currentTime = time; setCurrentTime(time); }} />
        </div>
        <button className="audio-speed-button" type="button" onClick={changePlaybackRate} aria-label={`Playback speed ${playbackRate} times`} title="Change playback speed">{playbackRate}×</button>
        <small className="audio-hint">Click a transcript timestamp to jump to that moment.</small>
    </section>;
}

function MeetingDetail({
    meeting,
    favorite,
    onFavorite,
    onBack,
    onToggle,
    editingTitle,
    titleDraft,
    onBeginTitleEdit,
    onTitleDraftChange,
    onSaveTitle,
    onCancelTitleEdit,
    onGenerateSummary,
    generatingSummary,
    onRetryTranscriptPersistence,
    retryingTranscriptPersistence,
    onDelete,
    onAddParticipant,
    onDeleteParticipant,
    onRenameSpeakers,
}) {
    const [showAddParticipant, setShowAddParticipant] = useState(false);
    const [newParticipantName, setNewParticipantName] = useState('');
    const [newParticipantEmail, setNewParticipantEmail] = useState('');
    const [newParticipantRole, setNewParticipantRole] = useState('');
    const [detailTab, setDetailTab] = useState('conversation');
    const transcriptGroups = useMemo(() => groupTranscript(meeting.transcript), [meeting.transcript]);

    function handleCreateParticipant(e) {
        e.preventDefault();
        if (!newParticipantName.trim()) return;
        onAddParticipant?.(meeting.id, {
            name: newParticipantName.trim(),
            email: newParticipantEmail.trim(),
            role: newParticipantRole.trim() || 'participant',
        });
        setNewParticipantName('');
        setNewParticipantEmail('');
        setNewParticipantRole('');
        setShowAddParticipant(false);
    }

    return <>
        <button className="back-button" onClick={onBack}><Icon name="back" size={14} /> Conversations</button>
        <div className="detail-heading">
            <div>
                <div className="eyebrow">{formatMeetingDate(meeting)}</div>
                {editingTitle ? <div className="title-editor"><input className="meeting-title-input" value={titleDraft} onChange={(event) => onTitleDraftChange(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter') onSaveTitle(); if (event.key === 'Escape') onCancelTitleEdit(); }} autoFocus /><button className="title-save-button" onClick={onSaveTitle}>Save</button><button className="title-cancel-button" onClick={onCancelTitleEdit}>Cancel</button></div> : <div className="title-line"><h1>{meeting.title}</h1><button className="edit-title-button" onClick={onBeginTitleEdit} aria-label="Edit meeting name" title="Edit meeting name">Edit</button></div>}
                <p className="detail-meta">{formatDuration(meeting.duration_seconds)} <span>·</span> {meeting.transcript?.length || 0} segments <span>·</span> {meeting.action_items?.length || 0} action items <span>·</span> {meeting.participants?.length || 0} participants</p>
            </div>
            <div className="detail-header-actions">
                <LiquidHeart active={favorite} onToggle={onFavorite} />
                <HoldConfirm className="delete-confirm" label="Delete meeting" onConfirm={onDelete} confirmation={`Delete ${meeting.title || 'this meeting'} and its transcript, decisions and action items?`}>
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
                        <path d="M4 7h16" />
                        <path d="M9 7V4h6v3" />
                        <path d="M6 7l1 13h10l1-13" />
                        <path d="M10 11v6" />
                        <path d="M14 11v6" />
                    </svg> Delete
                </HoldConfirm>
            </div>
        </div>
        <GlideTabs role="tablist" aria-label="Meeting details">
            <button className={`detail-tab ${detailTab === 'conversation' ? 'active' : ''}`} role="tab" aria-selected={detailTab === 'conversation'} onClick={() => setDetailTab('conversation')}>Conversation</button>
            <button className={`detail-tab ${detailTab === 'summary' ? 'active' : ''}`} role="tab" aria-selected={detailTab === 'summary'} onClick={() => setDetailTab('summary')}>Summary</button>
            <button className={`detail-tab ${detailTab === 'assistant' ? 'active' : ''}`} role="tab" aria-selected={detailTab === 'assistant'} onClick={() => setDetailTab('assistant')}>Ask this meeting</button>
            <button className={`detail-tab ${detailTab === 'speakers' ? 'active' : ''}`} role="tab" aria-selected={detailTab === 'speakers'} onClick={() => setDetailTab('speakers')}>
                Speakers <span className="detail-tab-count">{new Set((meeting.transcript || []).map((segment) => segment.speaker_id || segment.speaker).filter(Boolean)).size}</span>
            </button>
        </GlideTabs>
        <div hidden={detailTab !== 'assistant'}><MeetingAssistant key={meeting.id} meeting={meeting} onOpenMeeting={() => setDetailTab('conversation')} /></div>
        {detailTab !== 'assistant' && <div className={`detail-grid ${detailTab === 'speakers' ? 'speakers-view' : ''}`}>
            {detailTab === 'speakers' ? <SpeakerEditor meeting={meeting} onSave={onRenameSpeakers} /> : <>
            {detailTab === 'summary' ? (
                <section className="summary-banner">
                    <div className="summary-icon"><Icon name="spark" size={16} /></div>
                    <div className="summary-banner-body">
                        <div className="eyebrow">AI summary</div>
                        {meeting.summary
                            ? <SummaryContent summary={meeting.summary} />
                            : <p>This meeting has not been summarized yet.</p>}
                        {!meeting.summary && (
                            <button className="generate-summary-button" onClick={onGenerateSummary} disabled={generatingSummary}>
                                <Icon name="spark" size={14} />{generatingSummary ? 'Generating…' : 'Generate AI summary'}
                            </button>
                        )}
                    </div>
                </section>
            ) : (
            <div className="transcript-panel">
                <div className="panel-heading">
                    <h3>Transcript</h3>
                    <div className="panel-heading-actions">
                        {!String(meeting.id).startsWith('demo-') && (
                            <button className="text-button" onClick={onRetryTranscriptPersistence} disabled={retryingTranscriptPersistence}>
                                {retryingTranscriptPersistence ? 'Syncing…' : 'Sync transcript'}
                            </button>
                        )}
                    </div>
                </div>
                <MeetingAudio meeting={meeting} />
                {transcriptGroups.length
                    ? transcriptGroups.map((group, groupIndex) => (
                        <div className="transcript-group" key={`${group.speaker}-${groupIndex}`}>
                            <div className="speaker-avatar" style={{ backgroundColor: getAvatarColor(group.speaker) }}>{getInitials(group.speaker.replace('SPEAKER_', 'S '))}</div>
                            <div className="transcript-group-body">
                                <strong>{group.speaker?.replace('SPEAKER_', 'Speaker ')}</strong>
                                {group.segments.map((segment, index) => (
                                    <div className="transcript-line" key={`${segment.start}-${index}`}>
                                        <button className="timestamp" type="button">{formatTime(segment.start)}</button>
                                        <p>{segment.text}</p>
                                    </div>
                                ))}
                            </div>
                        </div>
                    ))
                    : <div className="empty-state transcript-empty-state"><span className="transcript-empty-icon"><Icon name="spark" size={18} /></span><p>Transcript segments will appear here after processing.</p></div>}
            </div>
            )}
            <aside className="detail-side">
                {detailTab !== 'summary' && <section className="panel meeting-notes-panel">
                    <div className="panel-heading"><h3>Meeting notes</h3><span className="notes-ai-label"><Icon name="spark" size={13} /> AI</span></div>
                    {meeting.summary ? <>
                        <p className="notes-preview">{getSummaryExcerpt(meeting.summary, 220)}</p>
                        <button className="text-button notes-generate" onClick={() => setDetailTab('summary')}>Show more</button>
                    </> : <>
                        <div className="empty-state">Create a concise summary from this conversation.</div>
                        <button className="text-button notes-generate" onClick={onGenerateSummary} disabled={generatingSummary}>
                            <Icon name="spark" size={13} />{generatingSummary ? 'Generating…' : 'Generate summary'}
                        </button>
                    </>}
                </section>}
                <div className="panel decisions-panel">
                    <div className="panel-heading"><h3>Decisions</h3><span className="count-badge">{meeting.decisions?.length || 0}</span></div>
                    {meeting.decisions?.map((decision) => <div className="decision" key={decision.id || decision.timestamp_seconds}><span className="decision-check"><Icon name="check" size={14} /></span><p>{decision.decision || decision.text}</p></div>)}
                    {!meeting.decisions?.length && <div className="empty-state">No decisions found.</div>}
                </div>
                <div className="panel participants-panel">
                    <div className="panel-heading">
                        <h3>Participants</h3>
                        <div className="panel-heading-actions">
                            <span className="count-badge">{meeting.participants?.length || 0}</span>
                            <button
                                className="panel-add-btn"
                                onClick={() => setShowAddParticipant(!showAddParticipant)}
                                title={showAddParticipant ? 'Close' : 'Add participant'}
                                aria-label="Add participant"
                            >
                                <Icon name={showAddParticipant ? 'close' : 'plus'} size={14} />
                            </button>
                        </div>
                    </div>

                    {showAddParticipant && (
                        <form className="add-participant-form" onSubmit={handleCreateParticipant}>
                            <input
                                className="participant-input"
                                placeholder="Name (required)"
                                value={newParticipantName}
                                onChange={(e) => setNewParticipantName(e.target.value)}
                                required
                                autoFocus
                            />
                            <div className="participant-form-row">
                                <input
                                    className="participant-input"
                                    placeholder="Email (optional)"
                                    type="email"
                                    value={newParticipantEmail}
                                    onChange={(e) => setNewParticipantEmail(e.target.value)}
                                />
                                <input
                                    className="participant-input"
                                    placeholder="Role (e.g. Host, Speaker)"
                                    value={newParticipantRole}
                                    onChange={(e) => setNewParticipantRole(e.target.value)}
                                />
                            </div>
                            <div className="participant-form-buttons">
                                <button type="submit" className="participant-submit-btn">Add participant</button>
                                <button type="button" className="participant-cancel-btn" onClick={() => setShowAddParticipant(false)}>Cancel</button>
                            </div>
                        </form>
                    )}

                    <div className="participant-list">
                        {meeting.participants?.map((participant) => (
                            <div className="participant-row" key={participant.id || participant.name}>
                                <div
                                    className="participant-avatar"
                                    style={{ backgroundColor: getAvatarColor(participant.name) }}
                                >
                                    {getInitials(participant.name)}
                                </div>
                                <div className="participant-meta">
                                    <div className="participant-name-row">
                                        <strong className="participant-name">{participant.name}</strong>
                                        {participant.role && (
                                            <span className="participant-role-pill">{participant.role}</span>
                                        )}
                                    </div>
                                    {(participant.email || participant.joined_at) && (
                                        <div className="participant-subtext">
                                            {participant.email && <span>{participant.email}</span>}
                                            {participant.email && participant.joined_at && <span> · </span>}
                                            {participant.joined_at && (
                                                <span>Joined {formatParticipantTime(participant.joined_at)}</span>
                                            )}
                                        </div>
                                    )}
                                </div>
                                {onDeleteParticipant && participant.id && (
                                    <button
                                        className="participant-remove-btn"
                                        onClick={() => onDeleteParticipant(meeting.id, participant.id)}
                                        title={`Remove ${participant.name}`}
                                        aria-label={`Remove ${participant.name}`}
                                    >
                                        <Icon name="close" size={12} />
                                    </button>
                                )}
                            </div>
                        ))}
                    </div>
                    {!meeting.participants?.length && !showAddParticipant && (
                        <div className="empty-state">No participants recorded yet.</div>
                    )}
                </div>
                <div className="panel">
                    <div className="panel-heading"><h3>Action items</h3><span className="count-badge">{meeting.action_items?.length || 0}</span></div>
                    {meeting.action_items?.map((item) => <ActionRow key={item.id} item={{ ...item, meetingId: meeting.id, meetingTitle: meeting.title }} onToggle={onToggle} />)}
                    {!meeting.action_items?.length && <div className="empty-state">No action items found.</div>}
                </div>
            </aside>
            </>}
        </div>}
    </>;
}

function OrganizationMembers() {
    const { user } = useAuth();
    const [members, setMembers] = useState([]);
    const [inviteName, setInviteName] = useState('');
    const [inviteEmail, setInviteEmail] = useState('');
    const [inviteRole, setInviteRole] = useState('member');
    const [notice, setNotice] = useState('');
    const [inviteLink, setInviteLink] = useState('');
    const [inviteLinkCopied, setInviteLinkCopied] = useState(false);

    async function loadMembers() {
        try {
            const { users } = await api.auth.listMembers();
            setMembers(users || []);
        } catch (error) {
            setNotice(error instanceof Error ? error.message : 'Could not load organization members.');
        }
    }

    useEffect(() => { loadMembers(); }, []);

    async function sendInvite(event) {
        event.preventDefault();
        try {
            const { token } = await api.auth.inviteMember({ email: inviteEmail, name: inviteName, role: inviteRole });
            const url = new URL(window.location.href);
            url.searchParams.set('invite', token);
            setInviteLink(url.toString());
            setInviteLinkCopied(false);
            setNotice(`Invitation sent to ${inviteEmail}.`);
            setInviteEmail('');
            setInviteName('');
        } catch (error) {
            setNotice(error instanceof Error ? error.message : 'Could not send invitation.');
        }
    }

    async function copyInviteLink() {
        try {
            await navigator.clipboard.writeText(inviteLink);
            setInviteLinkCopied(true);
        } catch {
            setNotice('Could not copy the invitation link.');
        }
    }

    async function changeRole(memberId, role) {
        const previous = members;
        setMembers((current) => current.map((m) => m.id === memberId ? { ...m, role } : m));
        try {
            await api.auth.updateUserRole(memberId, role);
        } catch {
            setMembers(previous);
            setNotice('Could not update role.');
        }
    }

    async function toggleActive(member) {
        const previous = members;
        setMembers((current) => current.map((m) => m.id === member.id ? { ...m, is_active: !m.is_active } : m));
        try {
            await api.auth.updateUser(member.id, { name: member.name, is_active: !member.is_active });
        } catch {
            setMembers(previous);
            setNotice('Could not update member.');
        }
    }

    return <section className="panel settings-panel members-panel">
        <h3>Team members</h3>
        <p className="settings-copy">Invite teammates to this workspace and manage their access.</p>
        {notice && <p className="settings-copy">{notice}</p>}
        <form className="invite-form" onSubmit={sendInvite}>
            <input className="settings-input" placeholder="Name" value={inviteName} onChange={(e) => setInviteName(e.target.value)} required />
            <input className="settings-input" type="email" placeholder="Email" value={inviteEmail} onChange={(e) => setInviteEmail(e.target.value)} required />
            <select className="settings-input" value={inviteRole} onChange={(e) => setInviteRole(e.target.value)}>
                <option value="viewer">Viewer</option>
                <option value="member">Member</option>
                <option value="admin">Admin</option>
            </select>
            <button className="primary-button" type="submit">Invite</button>
        </form>
        {inviteLink && <div className="invite-link-row">
            <input className="settings-input" aria-label="Invitation link" value={inviteLink} readOnly />
            <button className="primary-button" type="button" onClick={copyInviteLink}>
                {inviteLinkCopied ? 'Copied' : 'Copy link'}
            </button>
        </div>}
        <div className="member-list">
            {members.map((member) => {
                const isSelf = member.id === user?.id;
                const isOwner = member.role === 'owner';
                return (
                    <div className="member-row" key={member.id}>
                        <div><strong>{member.name}</strong><small>{member.email}</small></div>
                        {isOwner
                            ? <span className="owner-label">Owner</span>
                            : <select className="settings-input" value={member.role} onChange={(e) => changeRole(member.id, e.target.value)} disabled={isSelf}>
                                <option value="viewer">Viewer</option>
                                <option value="member">Member</option>
                                <option value="admin">Admin</option>
                            </select>}
                        <button className="refresh-button" onClick={() => toggleActive(member)} disabled={isSelf || isOwner}>
                            {member.is_active ? 'Deactivate' : 'Activate'}
                        </button>
                    </div>
                );
            })}
            {!members.length && <div className="empty-state">No other members yet.</div>}
        </div>
    </section>;
}

function Settings({ apiBaseUrl, apiOnline, workspaceName, onSaveApiBaseUrl, onSaveWorkspaceName, audioDevices, microphoneDeviceId, onSaveMicrophoneDevice, theme, onSaveTheme }) {
    const [draftUrl, setDraftUrl] = useState(apiBaseUrl);
    const [draftName, setDraftName] = useState(workspaceName);
    return <>
        <PageIntro eyebrow="Workspace" title="Settings" />
        <div className="settings-grid">
            <AISettings />
            <section className="panel settings-panel">
                <h3>Database</h3>
                <p className="settings-copy">Enter your personal PostgreSQL connection string. This field is not yet connected to database storage.</p>
                <label className="settings-label" htmlFor="database-url">Database connection string</label>
                <input id="database-url" className="settings-input" type="password" autoComplete="off" spellCheck={false} placeholder="postgresql://user:password@host:5432/database" />
            </section>
            <section className="panel settings-panel">
                <h3>Appearance</h3>
                <p className="settings-copy">Choose light or dark. You can also switch from the top bar.</p>
                <div className="theme-options">
                    <button
                        type="button"
                        className={`theme-option-btn ${theme === 'light' ? 'active' : ''}`}
                        onClick={() => onSaveTheme('light')}
                    >
                        <span className="theme-option-icon"><Icon name="sun" size={16} /></span>
                        <div>
                            <strong>Light</strong>
                            <small>Default workspace look</small>
                        </div>
                    </button>
                    <button
                        type="button"
                        className={`theme-option-btn ${theme === 'dark' ? 'active' : ''}`}
                        onClick={() => onSaveTheme('dark')}
                    >
                        <span className="theme-option-icon"><Icon name="moon" size={16} /></span>
                        <div>
                            <strong>Dark</strong>
                            <small>Lower contrast evenings</small>
                        </div>
                    </button>
                </div>
            </section>
            <section className="panel settings-panel"><h3>Local profile</h3><p className="settings-copy">Optional. This name stays on this computer and is used for the greeting.</p><label className="settings-label" htmlFor="workspace-name">Your name</label><input id="workspace-name" className="settings-input" value={draftName} onChange={(event) => setDraftName(event.target.value)} placeholder="Leave blank for a private workspace" /><button className="primary-button" onClick={() => onSaveWorkspaceName(draftName)}>Save local name</button></section><section className="panel settings-panel"><h3>Connection</h3><p className="settings-copy">Recordings and meeting queries go to this local service.</p><label className="settings-label" htmlFor="api-url">API base URL</label><input id="api-url" className="settings-input" value={draftUrl} onChange={(event) => setDraftUrl(event.target.value)} /><div className="connection-state"><span className={`status-dot ${apiOnline ? 'online' : ''}`}></span>{apiOnline ? 'Connected' : 'Unavailable'}<span className="connection-url">{apiBaseUrl}</span></div><button className="primary-button" onClick={() => onSaveApiBaseUrl(draftUrl)}>Save and test connection</button></section>
            <section className="panel settings-panel">
                <h3>Microphone</h3>
                <p className="settings-copy">
                    If Meet and this app conflict over your physical microphone, install a virtual
                    audio device (VB-Cable on Windows, BlackHole on macOS), set it as your Meet
                    input, and select it below — both apps can then read from it without contention.
                </p>
                <label className="settings-label" htmlFor="mic-device">Recording device</label>
                <select
                    id="mic-device"
                    className="settings-input"
                    value={microphoneDeviceId}
                    onChange={(event) => onSaveMicrophoneDevice(event.target.value)}
                >
                    <option value="">System default</option>
                    {audioDevices.map((device) => (
                        <option key={device.deviceId} value={device.deviceId}>
                            {device.label || `Microphone ${device.deviceId.slice(0, 6)}`}
                            {/(cable|blackhole|loopback|virtual)/i.test(device.label || '') ? ' (virtual — recommended)' : ''}
                        </option>
                    ))}
                </select>
            </section>
            <section className="panel settings-panel"><h3>Privacy</h3><p className="settings-copy">Audio is sent only to the backend URL above. This client does not add extra cloud AI services or store meeting data in browser storage.</p><div className="capability-list"><div><span className="status-dot online"></span><strong>Microphone recording</strong><small>Captured in the desktop webview</small></div><div><span className="status-dot online"></span><strong>Transcription and diarization</strong><small>Handled by the local backend</small></div><div><span className="status-dot"></span><strong>Semantic search and Q&amp;A</strong><small>Not exposed yet</small></div></div></section>
            <OrganizationMembers />
        </div>
    </>;
}
