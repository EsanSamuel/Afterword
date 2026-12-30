import { request } from './api';

const base = '/api/v1/rag/conversations';
const json = body => ({ method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

export const chat = {
    list: meetingId => request(`${base}${meetingId ? `?meeting_id=${encodeURIComponent(meetingId)}` : ''}`),
    create: (meetingId, title) => request(base, json({ meeting_id: meetingId || null, title })),
    get: id => request(`${base}/${encodeURIComponent(id)}`),
    append: (id, message) => request(`${base}/${encodeURIComponent(id)}/messages`, json(message)),
};
