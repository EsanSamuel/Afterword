export default function Icon({ name, size = 18 }) {
    const common = {
        width: size,
        height: size,
        viewBox: '0 0 24 24',
        fill: 'none',
        stroke: 'currentColor',
        strokeWidth: '1.8',
        strokeLinecap: 'round',
        strokeLinejoin: 'round',
        className: 'ui-icon',
        'aria-hidden': true,
    };
    switch (name) {
        case 'home':
            return <svg {...common}><path d="M4 11.5 12 4l8 7.5V20a1 1 0 0 1-1 1h-5v-6H10v6H5a1 1 0 0 1-1-1z" /></svg>;
        case 'meetings':
            return <svg {...common}><rect x="4" y="5" width="16" height="15" rx="2" /><path d="M8 3v4M16 3v4M4 10h16" /></svg>;
        case 'actions':
            return <svg {...common}><path d="M9 11.5 11 13.5 16 8.5" /><rect x="4" y="4" width="16" height="16" rx="3" /></svg>;
        case 'settings':
            return <svg {...common}><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H8a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V8c.3.6.9 1 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z" /></svg>;
        case 'search':
            return <svg {...common}><circle cx="11" cy="11" r="6.5" /><path d="m16 16 4 4" /></svg>;
        case 'sun':
            return <svg {...common}><circle cx="12" cy="12" r="4" /><path d="M12 3v2M12 19v2M4.2 4.2l1.4 1.4M18.4 18.4l1.4 1.4M3 12h2M19 12h2M4.2 19.8l1.4-1.4M18.4 5.6l1.4-1.4" /></svg>;
        case 'moon':
            return <svg {...common}><path d="M16 3a8 8 0 1 0 5 13 7 7 0 0 1-5-13z" /></svg>;
        case 'bot':
            return <svg {...common}><rect x="4" y="10" width="16" height="10" rx="2" /><circle cx="12" cy="5" r="2" /><path d="M12 7v3M9 15h.01M15 15h.01" /></svg>;
        case 'plus':
            return <svg {...common}><path d="M12 5v14M5 12h14" /></svg>;
        case 'close':
            return <svg {...common}><path d="M6 6l12 12M18 6 6 18" /></svg>;
        case 'people':
            return <svg {...common}><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="3" /><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75" /></svg>;
        case 'check':
            return <svg {...common}><path d="M5 12.5 9.5 17 19 7.5" /></svg>;
        case 'spark':
            return <svg {...common}><path d="M12 3v4M12 17v4M3 12h4M17 12h4M6.2 6.2l2.8 2.8M15 15l2.8 2.8M17.8 6.2 15 9M9 15l-2.8 2.8" /></svg>;
        case 'back':
            return <svg {...common}><path d="m15 6-6 6 6 6" /></svg>;
        case 'chevron':
            return <svg {...common}><path d="m9 6 6 6-6 6" /></svg>;
        case 'chevron-down':
            return <svg {...common}><path d="m6 9 6 6 6-6" /></svg>;
        case 'export':
            return <svg {...common}><path d="M12 3v12M8 7l4-4 4 4" /><path d="M5 14v5a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-5" /></svg>;
        case 'mic':
            return <svg {...common}><rect x="9" y="3" width="6" height="11" rx="3" /><path d="M5 11a7 7 0 0 0 14 0M12 18v3" /></svg>;
        case 'play':
            return <svg {...common} fill="currentColor" stroke="none"><path d="M7 4.8c0-.8.9-1.3 1.6-.9l11 7.1a1.2 1.2 0 0 1 0 2L8.6 20.1c-.7.5-1.6 0-1.6-.9z" /></svg>;
        case 'pause':
            return <svg {...common} fill="currentColor" stroke="none"><path d="M6 5.5A1.5 1.5 0 0 1 7.5 4h2A1.5 1.5 0 0 1 11 5.5v13A1.5 1.5 0 0 1 9.5 20h-2A1.5 1.5 0 0 1 6 18.5zm7 0A1.5 1.5 0 0 1 14.5 4h2A1.5 1.5 0 0 1 18 5.5v13a1.5 1.5 0 0 1-1.5 1.5h-2a1.5 1.5 0 0 1-1.5-1.5z" /></svg>;
        case 'rewind':
            return <svg {...common}><path d="M4 9V4m0 5h5" /><path d="M5.5 8a8 8 0 1 1-.1 8M12 8v8m0-8-2 2m2-2 2 2" /></svg>;
        case 'forward':
            return <svg {...common}><path d="M20 9V4m0 5h-5" /><path d="M18.5 8a8 8 0 1 0 .1 8M12 8v8m0-8-2 2m2-2 2 2" /></svg>;
        default:
            return null;
    }
}
