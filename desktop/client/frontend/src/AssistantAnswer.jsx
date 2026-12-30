import { Fragment } from 'react';

function normalize(text) {
    return String(text || '').replace(/\\([*#_\-`])/g, '$1').replace(/\r\n/g, '\n');
}

function inline(text) {
    return text.split(/(\*\*[^*]+\*\*|`[^`]+`|\(ID\s+\d+(?:,\s*ID\s+\d+)*\))/g).map((part, index) => {
        if (part.startsWith('**') && part.endsWith('**')) return <strong key={index}>{part.slice(2, -2)}</strong>;
        if (part.startsWith('`') && part.endsWith('`')) return <code key={index}>{part.slice(1, -1)}</code>;
        if (/^\(ID\s+\d+/.test(part)) return <span className="answer-reference" key={index}>{part.slice(1, -1)}</span>;
        return <Fragment key={index}>{part}</Fragment>;
    });
}

export default function AssistantAnswer({ text }) {
    const lines = normalize(text).split('\n');
    const blocks = [];
    let paragraph = [];
    let list = [];
    let ordered = false;
    const flushParagraph = () => {
        if (paragraph.length) blocks.push({ type: 'paragraph', text: paragraph.join(' ') });
        paragraph = [];
    };
    const flushList = () => {
        if (list.length) blocks.push({ type: ordered ? 'ordered' : 'list', items: list });
        list = [];
    };
    for (const raw of lines) {
        const line = raw.trim();
        if (!line) { flushParagraph(); flushList(); continue; }
        const bullet = line.match(/^([-*•]|\d+[.)])\s+(.+)$/);
        if (bullet) {
            flushParagraph();
            const nextOrdered = /^\d/.test(bullet[1]);
            if (list.length && nextOrdered !== ordered) flushList();
            ordered = nextOrdered;
            list.push(bullet[2]);
            continue;
        }
        const heading = line.match(/^#{1,6}\s+(.+)$/) || line.match(/^\*\*([^*]+)\*\*:?$/);
        if (heading) {
            flushParagraph(); flushList();
            blocks.push({ type: 'heading', text: heading[1].replace(/:$/, '') });
            continue;
        }
        if (list.length && /^\s{2,}/.test(raw)) { list[list.length - 1] += ` ${line}`; continue; }
        flushList();
        paragraph.push(line);
    }
    flushParagraph(); flushList();
    return <div className="assistant-answer">{blocks.map((block, index) => {
        if (block.type === 'heading') return <h4 key={index}>{inline(block.text)}</h4>;
        if (block.type === 'list' || block.type === 'ordered') {
            const Tag = block.type === 'ordered' ? 'ol' : 'ul';
            return <Tag key={index}>{block.items.map((item, i) => <li key={i}>{inline(item)}</li>)}</Tag>;
        }
        return <p key={index}>{inline(block.text)}</p>;
    })}</div>;
}
