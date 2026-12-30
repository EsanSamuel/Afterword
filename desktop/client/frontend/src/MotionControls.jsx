import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';

export function MotionToggle({ checked, onChange, label }) {
    const [moved, setMoved] = useState(false);
    return <button type="button" className={`motion-toggle ${checked ? 'is-on' : ''} ${moved ? 'has-moved' : ''}`} role="switch" aria-checked={checked} aria-label={label} onClick={() => { setMoved(true); onChange(); }}>
        <span className="motion-toggle-knob" />
    </button>;
}

export function MagneticButton({ children, className = '', ...props }) {
    function move(event) {
        if (event.pointerType !== 'mouse' || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
        const box = event.currentTarget.getBoundingClientRect();
        event.currentTarget.style.setProperty('--mx', `${(event.clientX - box.left - box.width / 2) * .12}px`);
        event.currentTarget.style.setProperty('--my', `${(event.clientY - box.top - box.height / 2) * .18}px`);
    }
    function reset(event) { event.currentTarget.style.removeProperty('--mx'); event.currentTarget.style.removeProperty('--my'); }
    return <button type="button" {...props} className={`magnetic-button ${className}`} onPointerMove={move} onPointerLeave={reset} onBlur={reset}>
        <span className="magnetic-label">{children}</span>
    </button>;
}

export function HoldConfirm({ children, onConfirm, label, className = '', confirmation }) {
    const timer = useRef(null);
    const completed = useRef(false);
    const wrapper = useRef(null);
    const trigger = useRef(null);
    const confirmButton = useRef(null);
    const [holding, setHolding] = useState(false);
    const [armed, setArmed] = useState(false);
    function cancel() { window.clearTimeout(timer.current); timer.current = null; setHolding(false); }
    function start() {
        if (timer.current) return;
        completed.current = false;
        setHolding(true);
        timer.current = window.setTimeout(() => {
            completed.current = true;
            cancel();
            onConfirm();
        }, 900);
    }
    useEffect(() => () => window.clearTimeout(timer.current), []);
    useEffect(() => {
        if (!holding) return undefined;
        const stop = () => { window.clearTimeout(timer.current); timer.current = null; setHolding(false); };
        window.addEventListener('pointerup', stop);
        window.addEventListener('pointercancel', stop);
        window.addEventListener('blur', stop);
        return () => { window.removeEventListener('pointerup', stop); window.removeEventListener('pointercancel', stop); window.removeEventListener('blur', stop); };
    }, [holding]);
    useEffect(() => {
        if (!armed) return undefined;
        confirmButton.current?.focus();
        function outside(event) { if (!wrapper.current?.contains(event.target)) setArmed(false); }
        function escape(event) { if (event.key === 'Escape') { setArmed(false); trigger.current?.focus(); } }
        document.addEventListener('pointerdown', outside);
        document.addEventListener('keydown', escape);
        return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', escape); };
    }, [armed]);
    return <span className="hold-confirm-wrap" ref={wrapper}><button type="button" ref={trigger} className={`hold-confirm ${holding ? 'is-holding' : ''} ${className}`} aria-label={label?.replace('Hold to delete', 'Delete') || 'Confirm action'} aria-expanded={armed} title="Click to confirm or hold to delete"
        onPointerDown={event => {
            if (event.button !== 0 || armed) return;
            start();
            try { event.currentTarget.setPointerCapture(event.pointerId); } catch { /* Trackpads may not support capture. */ }
        }}
        onPointerMove={event => {
            if (!holding) return;
            const box = event.currentTarget.getBoundingClientRect();
            if (event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom) cancel();
        }}
        onContextMenu={event => { if (holding) event.preventDefault(); }}
        onPointerUp={cancel} onPointerCancel={cancel} onLostPointerCapture={cancel} onBlur={cancel}
        onClick={() => {
            if (!completed.current) setArmed(true);
            completed.current = false;
        }}><span>{holding ? 'Keep holding…' : children}</span></button>
        {armed && <span className="confirm-popover" role="group" aria-label="Confirm deletion">
            <span className="confirm-copy">{confirmation || 'Delete this item?'}</span>
            <span className="confirm-actions"><button type="button" onClick={() => { setArmed(false); trigger.current?.focus(); }}>Cancel</button>
                <button type="button" ref={confirmButton} onClick={() => { setArmed(false); onConfirm(); }}>Confirm delete</button></span>
        </span>}
    </span>;
}

export function GlideTabs({ children, ...props }) {
    const ref = useRef(null);
    const indicator = useRef(null);
    const previous = useRef(null);
    const animation = useRef(null);
    useLayoutEffect(() => {
        const node = ref.current;
        function measure() {
            const active = node.querySelector('[role="tab"][aria-selected="true"]');
            if (!active || !indicator.current) return;
            const next = { left: active.offsetLeft, width: active.offsetWidth };
            const old = previous.current;
            if (old && old.left === next.left && old.width === next.width) return;
            animation.current?.cancel();
            indicator.current.style.left = `${next.left}px`;
            indicator.current.style.width = `${next.width}px`;
            if (old && !window.matchMedia('(prefers-reduced-motion: reduce)').matches && indicator.current.animate) {
                const left = Math.min(old.left, next.left);
                const right = Math.max(old.left + old.width, next.left + next.width);
                animation.current = indicator.current.animate([
                    { left: `${old.left}px`, width: `${old.width}px` },
                    { left: `${left}px`, width: `${right - left}px`, offset: .42 },
                    { left: `${next.left}px`, width: `${next.width}px` },
                ], { duration: 400, easing: 'cubic-bezier(.2,.8,.2,1)' });
            }
            previous.current = next;
        }
        measure();
        const observer = new ResizeObserver(measure);
        observer.observe(node);
        node.querySelectorAll('[role="tab"]').forEach(tab => observer.observe(tab));
        return () => observer.disconnect();
    });
    useEffect(() => () => animation.current?.cancel(), []);
    function navigate(event) {
        if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
        const tabs = [...ref.current.querySelectorAll('[role="tab"]')];
        const index = tabs.indexOf(document.activeElement);
        if (index < 0 || !tabs.length) return;
        event.preventDefault();
        const next = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : (index + (event.key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length;
        tabs[next].focus(); tabs[next].click();
    }
    return <div {...props} ref={ref} className="detail-tabs glide-tabs" onKeyDown={navigate}>{children}<span ref={indicator} className="glide-indicator" aria-hidden="true" /></div>;
}

export function OriginMenu({ label, items }) {
    const [open, setOpen] = useState(false);
    const ref = useRef(null);
    const trigger = useRef(null);
    useEffect(() => {
        if (!open) return undefined;
        function outside(event) { if (!ref.current?.contains(event.target)) setOpen(false); }
        function escape(event) { if (event.key === 'Escape') { setOpen(false); trigger.current?.focus(); } }
        document.addEventListener('pointerdown', outside);
        document.addEventListener('keydown', escape);
        return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', escape); };
    }, [open]);
    return <div className="origin-menu" ref={ref}>
        <button type="button" ref={trigger} className="text-button" aria-expanded={open} onClick={() => setOpen(!open)}>{label}</button>
        {open && <div className="origin-menu-panel">{items.map(item => <button type="button" key={item.label} onClick={() => { setOpen(false); item.action(); }}>{item.label}</button>)}</div>}
    </div>;
}

export function ExpandSearch({ value, onChange, focusRequest }) {
    const [expanded, setExpanded] = useState(Boolean(value));
    const input = useRef(null);
    useEffect(() => { if (focusRequest) setExpanded(true); }, [focusRequest]);
    useEffect(() => { if (expanded) input.current?.focus(); }, [expanded]);
    return <div className={`expand-search ${expanded ? 'expanded' : ''}`}>
        <button type="button" aria-label={expanded ? 'Close search' : 'Search conversations'} onClick={() => { if (expanded) onChange(''); setExpanded(!expanded); }}>
            <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true"><circle cx="11" cy="11" r="6.5" /><path d="m16 16 4 4" /></svg>
        </button>
        <input ref={input} value={value} onChange={event => onChange(event.target.value)} placeholder="Search conversations" aria-label="Search conversations" tabIndex={expanded ? 0 : -1} aria-hidden={!expanded} />
    </div>;
}

export function SkeletonHandoff({ loading, children }) {
    const [phase, setPhase] = useState(loading ? 'loading' : 'ready');
    const wasLoading = useRef(loading);
    useEffect(() => {
        if (loading) { wasLoading.current = true; setPhase('loading'); return undefined; }
        if (!wasLoading.current) return undefined;
        wasLoading.current = false;
        setPhase('revealing');
        const timer = window.setTimeout(() => setPhase('ready'), 500);
        return () => window.clearTimeout(timer);
    }, [loading]);
    return <div className={`skeleton-handoff ${phase}`}>
        {phase !== 'ready' && <div className="skeleton-layer" role="status" aria-label="Loading conversations"><i /><i /><i /></div>}
        <div className="handoff-content" aria-hidden={phase === 'loading' || undefined} inert={phase === 'loading' || undefined}>{children}</div>
    </div>;
}

export function VelocitySeek({ value, max, onChange, label, progress }) {
    const [dragging, setDragging] = useState(false);
    const last = useRef(null);
    const bubble = useRef(null);
    function move(event) {
        if (!last.current || !bubble.current) return;
        const now = performance.now();
        const speed = (event.clientX - last.current.x) / Math.max(8, now - last.current.time);
        bubble.current.style.setProperty('--tilt', `${Math.max(-18, Math.min(18, speed * 12))}deg`);
        last.current = { x: event.clientX, time: now };
    }
    function stop() { last.current = null; setDragging(false); bubble.current?.style.setProperty('--tilt', '0deg'); }
    return <div className="velocity-seek" onPointerMove={move} onPointerUp={stop} onPointerCancel={stop} onPointerLeave={stop} style={{ '--seek-position': progress }}>
        <span ref={bubble} className={`seek-bubble ${dragging ? 'visible' : ''}`} aria-hidden="true">{label}</span>
        <input className="audio-seek" type="range" min="0" max={max || 1} step="0.1" value={value} disabled={!max}
            style={{ '--audio-progress': progress }} aria-label="Seek through recording" onChange={onChange}
            onPointerDown={event => { last.current = { x: event.clientX, time: performance.now() }; setDragging(true); }} onBlur={stop} />
    </div>;
}

export function LiquidHeart({ active, onToggle }) {
    const id = `heart${useId().replace(/[^a-zA-Z0-9]/g, '')}`;
    const shape = 'M12 20.5 4.1 12.7C-.6 7.8 5.9 1 11 6.1L12 7.2l1-1.1c5.1-5.1 11.6 1.7 6.9 6.6Z';
    return <button type="button" className={`liquid-heart ${active ? 'filled' : ''}`} aria-label={active ? 'Remove from favorites' : 'Add to favorites'} aria-pressed={active} onClick={onToggle}>
        <svg viewBox="0 0 24 24" width="22" height="22" aria-hidden="true">
            <defs><clipPath id={id}><path d={shape} /></clipPath></defs>
            <g clipPath={`url(#${id})`}><path className="heart-liquid" d="M-4 13 Q2 10 8 13 T20 13 T32 13 V28 H-4Z" /></g>
            <path d={shape} fill="none" stroke="currentColor" strokeWidth="1.6" />
        </svg>
    </button>;
}
