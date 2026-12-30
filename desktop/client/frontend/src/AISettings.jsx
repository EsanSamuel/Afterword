import { useEffect, useState } from 'react';
import { request } from './services/api';
import { HoldConfirm } from './MotionControls';
import './AISettings.css';

const root = '/api/v1/settings';
const json = (method, body) => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
const size = bytes => bytes == null ? 'Unavailable' : `${(bytes / 1024 ** 3).toFixed(1)} GB`;

export default function AISettings() {
    const [data, setData] = useState(null);
    const [status, setStatus] = useState('checking');
    const [generation, setGeneration] = useState('');
    const [rag, setRag] = useState('');
    const [name, setName] = useState('');
    const [job, setJob] = useState(null);
    const [info, setInfo] = useState(null);
    const [hardware, setHardware] = useState(null);
    const [hardwareBusy, setHardwareBusy] = useState(false);
    const [notice, setNotice] = useState('');

    async function refresh() {
        setStatus('checking');
        try {
            const result = await request(`${root}/models`);
            setData(result);
            setGeneration(result.saved.generation || result.active.generation);
            setRag(result.saved.rag || result.active.rag);
            setStatus('connected');
        } catch (error) { setStatus('disconnected'); setNotice(error.message); }
    }
    useEffect(() => { refresh(); }, []);
    useEffect(() => {
        if (!job?.id || job.state !== 'running') return undefined;
        let active = true;
        const timer = window.setInterval(async () => {
            try {
                const next = await request(`${root}/models/pulls/${job.id}`);
                if (!active) return;
                setJob(next);
                if (next.state === 'completed') { setNotice('Model download completed.'); refresh(); }
                if (next.state === 'failed') setNotice(next.error || 'Download failed.');
            } catch (error) { if (active) { setNotice(error.message); setJob(current => ({ ...current, state: 'failed' })); } }
        }, 1000);
        return () => { active = false; window.clearInterval(timer); };
    }, [job?.id, job?.state]);

    async function pull(event) {
        event.preventDefault();
        try { setNotice(''); setJob(await request(`${root}/models/pulls`, json('POST', { name: name.trim() }))); setName(''); }
        catch (error) { setNotice(error.message); }
    }
    async function cancel() {
        try { await request(`${root}/models/pulls/${job.id}`, { method: 'DELETE' }); }
        catch (error) { setNotice(error.message); }
    }
    async function save(event) {
        event.preventDefault();
        try {
            await request(`${root}/models/preferences`, json('PUT', { generation, rag }));
            setNotice('Preferences saved. Restart the backend to apply them. Environment settings take precedence.');
        } catch (error) { setNotice(error.message); }
    }
    async function showInfo(model) {
        try { setInfo({ name: model, data: await request(`${root}/models/info?name=${encodeURIComponent(model)}`) }); }
        catch (error) { setNotice(error.message); }
    }
    async function remove(model) {
        try { await request(`${root}/models?name=${encodeURIComponent(model)}`, { method: 'DELETE' }); setNotice('Model deleted.'); await refresh(); }
        catch (error) { setNotice(error.message); }
    }
    async function checkHardware() {
        setHardwareBusy(true);
        try { setHardware(await request(`${root}/hardware`)); }
        catch (error) { setNotice(error.message); }
        finally { setHardwareBusy(false); }
    }
    const progress = job?.progress;
    const percent = progress?.total > 0 ? Math.min(100, Math.round(progress.completed / progress.total * 100)) : null;
    const selectedSizes = data?.models.filter(model => model.name === generation || model.name === rag) || [];
    return <>
        <section className="panel settings-panel ai-settings">
            <div className="ai-settings-heading"><h3>AI &amp; models</h3><span className={`ai-status ${status}`}>{status}</span></div>
            <p className="settings-copy">Manage models on the configured Ollama server. Connection settings are supplied by the backend environment.</p>
            <button className="text-button" onClick={refresh} disabled={status === 'checking'}>Test connection</button>
            {notice && <p className="ai-notice" role="status">{notice}</p>}
            {status === 'connected' && data && <>
                <form onSubmit={save} className="ai-settings-form">
                    <h4>Default models</h4>
                    {[["Generation & summarization", generation, setGeneration], ["Meeting assistant", rag, setRag]].map(([label, value, change]) =>
                        <label key={label}>{label}<select className="settings-input" value={value} onChange={event => change(event.target.value)}>
                            {!data.models.some(model => model.name === value) && <option value={value}>{value || 'Select a model'} (not listed)</option>}
                            {data.models.map(model => <option key={model.name} value={model.name}>{model.name}</option>)}
                        </select></label>)}
                    <p className="settings-copy">Active embedding model · {data.embedding}. Changing it requires reindexing.</p>
                    {(data.overrides?.generation || data.overrides?.rag) && <p className="ai-notice">Environment overrides are active for {[data.overrides.generation && 'generation', data.overrides.rag && 'meeting assistant'].filter(Boolean).join(' and ')}. Saved choices take effect after those overrides are removed.</p>}
                    {data.provider !== 'ollama' && <p className="ai-notice">The active generation provider is {data.provider}. These preferences apply when Ollama is selected.</p>}
                    <button className="primary-button" disabled={data.provider !== 'ollama'}>Save model preferences</button>
                </form>
                <h4>Installed models</h4>
                {!data.models.length && <p className="settings-copy">No models are installed.</p>}
                {data.models.map(model => <div className="ai-model-row" key={model.name}>
                    <div><strong>{model.name}</strong><small>{size(model.size)}</small></div>
                    <button className="text-button" onClick={() => showInfo(model.name)}>Info</button>
                    <HoldConfirm className="delete-confirm" label={`Delete ${model.name}`} confirmation={`Delete ${model.name} from Ollama?`} onConfirm={() => remove(model.name)}>Delete</HoldConfirm>
                </div>)}
                {info && <details open className="ai-model-info"><summary>{info.name} details</summary><pre>{JSON.stringify(info.data, null, 2)}</pre></details>}
                <form className="ai-settings-form" onSubmit={pull}>
                    <label>Download a model<input className="settings-input" value={name} onChange={event => setName(event.target.value)} placeholder="Ollama model name" /></label>
                    <button className={`primary-button progress-button ${job?.state === 'running' ? 'running' : ''}`} style={{ '--progress': `${percent ?? 0}%` }} disabled={!name.trim() || job?.state === 'running'}>{job?.state === 'running' ? `Downloading${percent != null ? ` ${percent}%` : '…'}` : 'Download'}</button>
                </form>
                {job && <div className="ai-download"><strong>{job.model}</strong> · {job.state} · {progress?.status || 'Starting'}
                    {percent != null && <progress max="100" value={percent}>{percent}%</progress>}
                    {job.state === 'running' && <button className="text-button" onClick={cancel}>Cancel</button>}
                </div>}
            </>}
        </section>
        <section className="panel settings-panel ai-settings">
            <h3>Hardware &amp; performance</h3><p className="settings-copy">Check resources on the backend machine when needed.</p>
            <button className="text-button" onClick={checkHardware} disabled={hardwareBusy}>{hardwareBusy ? 'Checking…' : 'Check hardware'}</button>
            {hardware && <dl className="hardware-list">
                <div><dt>CPU</dt><dd>{hardware.cpu || 'Unknown'} · {hardware.logical_cpus} logical cores{hardware.cpu_percent != null ? ` · ${hardware.cpu_percent.toFixed(0)}%` : ''}</dd></div>
                <div><dt>Memory</dt><dd>{size(hardware.ram_available)} available of {size(hardware.ram_total)}</dd></div>
                <div><dt>Disk</dt><dd>{size(hardware.disk_free)} free of {size(hardware.disk_total)}</dd></div>
                <div><dt>GPU</dt><dd>{hardware.gpus.length ? hardware.gpus.map(gpu => `${gpu.name} · ${gpu.free_mib} / ${gpu.total_mib} MiB free · ${gpu.utilization_percent}%`).join('; ') : hardware.gpu_status}</dd></div>
            </dl>}
            {hardware && selectedSizes.filter(model => hardware.ram_available > 0 && model.size > hardware.ram_available).map(model =>
                <p className="ai-notice" key={model.name}>Estimated warning · {model.name} is larger than available RAM. Runtime memory needs may vary.</p>)}
            {hardware && selectedSizes.filter(model => hardware.gpus.length && model.size > Math.max(...hardware.gpus.map(gpu => gpu.free_mib * 1024 ** 2))).map(model =>
                <p className="ai-notice" key={model.name}>Estimated warning · {model.name} may exceed the free memory on a single GPU.</p>)}
        </section>
    </>;
}
