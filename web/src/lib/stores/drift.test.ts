import { get } from 'svelte/store';
import { beforeEach, expect, it, vi } from 'vitest';

const GET = vi.fn();
vi.mock('../api/client', () => ({ api: { GET: (...a: unknown[]) => GET(...a) } }));
import { draft } from './draft';
import { connectDrift, dhcpdLoad, drift, live, onDns, onDrift, onSessionEnded, reconnect } from './drift';

class FakeES {
	static made: FakeES[] = [];
	onopen: (() => void) | null = null;
	onerror: (() => void) | null = null;
	readyState = 1;
	closed = false;
	listeners: Record<string, ((e: { data: string }) => void)[]> = {};
	constructor(public url: string) {
		FakeES.made.push(this);
	}
	addEventListener(n: string, f: (e: { data: string }) => void) {
		(this.listeners[n] ??= []).push(f);
	}
	close() {
		this.closed = true;
	}
	fire(n: string, data: unknown) {
		for (const f of this.listeners[n] ?? []) f({ data: JSON.stringify(data) });
	}
}
// the calls other than the log catch-up and the draft read the stream's open makes
const isBaseline = (c: unknown[]) => c[0] === '/v1/dhcp-events' && (c[1] as { params?: { query?: { type?: string[] } } })?.params?.query?.type?.[0] === 'ddns-failure';
const otherCalls = () => GET.mock.calls.filter((c) => c[0] !== '/v1/log' && c[0] !== '/v1/draft' && !isBaseline(c)).length;
const cur = { id: 'a', kind: 'drift', detected_at: '2026-12-05T10:00:00Z', changed: [], parse_error: '' };

beforeEach(() => {
	connectDrift((u) => new FakeES(u) as unknown as EventSource)(); // drops a stream an earlier test left open
	FakeES.made = [];
	GET.mockReset();
	GET.mockResolvedValue({ data: { current: cur } });
	drift.set(null);
	live.set('ok');
});

it('open reads GET /v1/drift once and holds current; reconnect reads again', async () => {
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	expect(es.url).toBe('/api/v1/events');
	es.onopen?.();
	await vi.waitFor(() => expect(get(drift)?.kind).toBe('drift'));
	expect(otherCalls()).toBe(1);
	es.onopen?.();
	await vi.waitFor(() => expect(otherCalls()).toBe(2));
	close();
});

it('a drift event updates the store and calls listeners', () => {
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const f = vi.fn();
	const off = onDrift(f);
	FakeES.made[0].fire('drift', { id: 'b', kind: 'clear', detected_at: 'x', summary: 's', changed_count: 0 });
	expect(get(drift)?.kind).toBe('clear');
	expect(f).toHaveBeenCalledTimes(1);
	off();
	FakeES.made[0].fire('drift', { id: 'c', kind: 'drift', detected_at: 'x', summary: 's', changed_count: 1 });
	expect(f).toHaveBeenCalledTimes(1);
	close();
});

it('connect twice makes one EventSource; close closes it', () => {
	const mk = (u: string) => new FakeES(u) as unknown as EventSource;
	const c1 = connectDrift(mk);
	connectDrift(mk);
	expect(FakeES.made).toHaveLength(1);
	c1();
	expect(FakeES.made[0].closed).toBe(true);
});

it('a drift event triggers exactly one GET /v1/drift and its draft_overlap lands in the store', async () => {
	const overlap = [{ index: 0, reason: 'subnet 10.0.0.0/24 was edited' }];
	GET.mockResolvedValue({ data: { current: { ...cur, draft_overlap: overlap } } });
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	FakeES.made[0].fire('drift', { id: 'b', kind: 'drift', detected_at: 'x', summary: 's', changed_count: 1 });
	await vi.waitFor(() => expect(get(drift)?.draft_overlap).toEqual(overlap));
	expect(otherCalls()).toBe(1);
	close();
});

it('a dhcpd event reads GET /v1/drift once and sets dhcpdLoad', async () => {
	const d = { state: 'stale', started_at: 's', file_changed_at: 'f' };
	GET.mockResolvedValue({ data: { current: cur, dhcpd: d } });
	dhcpdLoad.set(null);
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	FakeES.made[0].fire('dhcpd', {});
	await vi.waitFor(() => expect(get(dhcpdLoad)).toEqual(d));
	expect(otherCalls()).toBe(1);
	close();
});

it('a dhcpd-gate event reads GET /v1/drift once and sets dhcpdLoad', async () => {
	const d = { state: 'unknown', started_at: '', file_changed_at: '', loaded_at: '', gate: { open: false, reason: 'dhcpd-died', since: 's' } };
	GET.mockResolvedValue({ data: { current: cur, dhcpd: d } });
	dhcpdLoad.set(null);
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	FakeES.made[0].fire('dhcpd-gate', { open: false, reason: 'dhcpd-died', since: 's' });
	await vi.waitFor(() => expect(get(dhcpdLoad)).toEqual(d));
	expect(otherCalls()).toBe(1);
	close();
});

it('a dhcp-event goes to the events store; reconnect re-reads the events once', async () => {
	const ev = await import('./events');
	GET.mockReset();
	GET.mockResolvedValue({ data: { items: [], next: '', subscriber: {} }, response: { ok: true } });
	ev.resetEvents();
	await ev.loadEvents({ types: [], ip: '', mac: '' });
	GET.mockClear();
	GET.mockResolvedValue({ data: { current: cur, items: [], next: '', subscriber: {} }, response: { ok: true } });
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	es.fire('dhcp-event', { id: 'x1', type: 'ddns-failure', time: '2026-12-10T10:00:00Z', ip: '', mac: '', name: '', line: '', detail: {} });
	expect(get(ev.ddns)?.count).toBe(1);
	expect(get(ev.events).map((e) => e.id)).toEqual(['x1']);
	es.onopen?.();
	await vi.waitFor(() => expect(GET).toHaveBeenCalledWith('/v1/dhcp-events', expect.anything()));
	expect(GET.mock.calls.filter((c) => c[0] === '/v1/dhcp-events' && !isBaseline(c))).toHaveLength(1);
	close();
});

it('a dhcp-events-missed re-reads the events and the ddns baseline once', async () => {
	const ev = await import('./events');
	GET.mockReset();
	GET.mockResolvedValue({ data: { items: [], next: '', subscriber: {} }, response: { ok: true } });
	ev.resetEvents();
	await ev.loadEvents({ types: [], ip: '', mac: '' });
	GET.mockClear();
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	FakeES.made[0].fire('dhcp-events-missed', {});
	await vi.waitFor(() => expect(GET.mock.calls.filter((c) => c[0] === '/v1/dhcp-events')).toHaveLength(2));
	const calls = GET.mock.calls.filter((c) => c[0] === '/v1/dhcp-events');
	expect(calls.filter(isBaseline)).toHaveLength(1);
	expect(calls.filter((c) => !isBaseline(c))).toHaveLength(1);
	close();
});

it('a malformed dhcp-event is dropped with a warning and counted', async () => {
	const ev = await import('./events');
	ev.resetEvents();
	const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	for (const f of es.listeners['dhcp-event']) f({ data: '{"secret": not json' });
	expect(warn).toHaveBeenCalledTimes(1);
	expect(warn.mock.calls[0][0]).toBe('dhcp-event dropped');
	expect(JSON.stringify(warn.mock.calls[0])).not.toContain('secret');
	expect(get(ev.eventsDropped)).toBe(1);
	warn.mockRestore();
	close();
});

it('a dns event calls the onDns listeners until they unsubscribe', () => {
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const f = vi.fn();
	const off = onDns(f);
	FakeES.made[0].fire('dns', {});
	expect(f).toHaveBeenCalledTimes(1);
	off();
	FakeES.made[0].fire('dns', {});
	expect(f).toHaveBeenCalledTimes(1);
	close();
});

it('deploy-step and deploy-result feed the operation store, log-line its listeners, reconnect reloads a running operation', async () => {
	const { operation, startOperation } = await import('./operations');
	const { onLogLine } = await import('./drift');
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	startOperation('d1', 'deployment');
	es.fire('deploy-step', { id: 'd1', kind: 'deployment', step: 'test', state: 'ok', at: 't' });
	expect(get(operation)?.steps).toHaveLength(1);
	const f = vi.fn();
	const off = onLogLine(f);
	es.fire('log-line', { seq: 1, time: 't', line: 'x' });
	expect(f).toHaveBeenCalledWith({ seq: 1, time: 't', line: 'x' });
	off();
	GET.mockResolvedValue({ data: { id: 'd1', steps: [], result: { http_status: 201, body: {} } } });
	es.onopen?.();
	await vi.waitFor(() => expect(GET).toHaveBeenCalledWith('/v1/deployments/{id}', { params: { path: { id: 'd1' } } }));
	es.fire('deploy-result', { id: 'd1', kind: 'deployment', status: 'applied', http_status: 201, body: {} });
	expect(get(operation)?.result?.http_status).toBe(201);
	close();
});

it('lines logged while the stream was down reach the log listeners after the reconnect, once', async () => {
	const { onLogLine } = await import('./drift');
	const page = (seqs: number[]) => ({ data: { lines: seqs.map((seq) => ({ seq, time: 't', line: 'l' + seq })).reverse(), page: { total: seqs.length, limit: 200 } } });
	GET.mockImplementation(async (path: string) => (path === '/v1/log' ? page(logSeqs) : { data: { current: cur } }));
	let logSeqs = [1, 2];
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	const f = vi.fn();
	const off = onLogLine(f);
	es.onopen?.(); // the first open only notes where the log stands
	await vi.waitFor(() => expect(GET).toHaveBeenCalledWith('/v1/log', expect.anything()));
	await new Promise((r) => setTimeout(r, 0));
	expect(f).not.toHaveBeenCalled();
	es.fire('log-line', { seq: 3, time: 't', line: 'l3' });
	logSeqs = [1, 2, 3, 4, 5]; // 4 and 5 were logged while the stream was down
	es.onopen?.();
	await vi.waitFor(() => expect(f).toHaveBeenCalledTimes(3));
	expect(f.mock.calls.map((c) => c[0].seq)).toEqual([3, 4, 5]);
	off();
	close();
});

it('a log older than the last seen (an older API instance) resets the mark and delivers nothing', async () => {
	const { onLogLine } = await import('./drift');
	const page = (seqs: number[]) => ({ data: { lines: seqs.map((seq) => ({ seq, time: 't', line: 'l' + seq })).reverse(), page: { total: seqs.length, limit: 200 } } });
	let logSeqs = [5000, 5001];
	GET.mockImplementation(async (path: string) => (path === '/v1/log' ? page(logSeqs) : { data: { current: cur } }));
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	const f = vi.fn();
	const off = onLogLine(f);
	es.onopen?.();
	await vi.waitFor(() => expect(GET).toHaveBeenCalledWith('/v1/log', expect.anything()));
	await new Promise((r) => setTimeout(r, 0));
	logSeqs = [1, 2];
	es.onopen?.();
	await new Promise((r) => setTimeout(r, 10));
	expect(f).not.toHaveBeenCalled();
	logSeqs = [1, 2, 3];
	es.onopen?.();
	await vi.waitFor(() => expect(f).toHaveBeenCalledTimes(1));
	expect(f.mock.calls[0][0].seq).toBe(3);
	off();
	close();
});

const mkES = (u: string) => new FakeES(u) as unknown as EventSource;

it('session-ended closes the stream and reports the reason', () => {
	connectDrift(mkES);
	const got: string[] = [];
	const off = onSessionEnded((r) => got.push(r));
	FakeES.made[0].fire('session-ended', { reason: 'logout' });
	expect(FakeES.made[0].closed).toBe(true);
	expect(got).toEqual(['logout']);
	const close = connectDrift(mkES);
	expect(FakeES.made).toHaveLength(2);
	close();
	off();
});

it('session-ended without a reason reports invalid', () => {
	const close = connectDrift(mkES);
	const got: string[] = [];
	const off = onSessionEnded((r) => got.push(r));
	FakeES.made[0].fire('session-ended', {});
	expect(got).toEqual(['invalid']);
	close();
	off();
});

it('a refused stream with no session reports expired', async () => {
	GET.mockImplementation((p: string) => Promise.resolve(p === '/v1/session' ? { response: { status: 401 } } : { data: { current: cur } }));
	const close = connectDrift(mkES);
	const got: string[] = [];
	const off = onSessionEnded((r) => got.push(r));
	const es = FakeES.made[0];
	es.readyState = 2;
	es.onerror?.();
	expect(es.closed).toBe(true);
	await vi.waitFor(() => expect(got).toEqual(['expired']));
	close();
	off();
});

const live200 = () => GET.mockImplementation((p: string) => Promise.resolve(p === '/v1/session' ? { response: { status: 200 } } : { data: { current: cur } }));
const refuse = (es: FakeES) => {
	es.readyState = 2;
	es.onerror?.();
};
const last = () => FakeES.made[FakeES.made.length - 1];

it('a refused stream with a live session is opened again after 5 s, with no session-ended report', async () => {
	vi.useFakeTimers();
	live200();
	const close = connectDrift(mkES);
	const got: string[] = [];
	const off = onSessionEnded((r) => got.push(r));
	refuse(FakeES.made[0]);
	await vi.advanceTimersByTimeAsync(4900);
	expect(FakeES.made.length).toBe(1);
	await vi.advanceTimersByTimeAsync(100);
	expect(FakeES.made.length).toBe(2);
	expect(got).toEqual([]);
	expect(FakeES.made[0].closed).toBe(true);
	close();
	off();
	vi.useRealTimers();
});

it('five refusals in a row stop it; reconnect starts again', async () => {
	vi.useFakeTimers();
	live200();
	const close = connectDrift(mkES);
	refuse(FakeES.made[0]);
	for (const s of [5, 15, 30, 60, 120]) {
		await vi.advanceTimersByTimeAsync(s * 1000);
		refuse(last());
	}
	await vi.advanceTimersByTimeAsync(0);
	expect(FakeES.made.length).toBe(6);
	expect(get(live)).toBe('stopped');
	await vi.advanceTimersByTimeAsync(600_000);
	expect(FakeES.made.length).toBe(6);
	reconnect();
	expect(FakeES.made.length).toBe(7);
	expect(get(live)).toBe('retrying');
	last().onopen?.();
	expect(get(live)).toBe('ok');
	close();
	vi.useRealTimers();
});

it('the band waits 10 s', async () => {
	vi.useFakeTimers();
	const close = connectDrift(mkES);
	const es = FakeES.made[0];
	es.readyState = 0;
	es.onerror?.();
	await vi.advanceTimersByTimeAsync(9900);
	expect(get(live)).toBe('ok');
	await vi.advanceTimersByTimeAsync(100);
	expect(get(live)).toBe('retrying');
	es.onopen?.();
	expect(get(live)).toBe('ok');
	close();
	vi.useRealTimers();
});

it('a stream that opens and drops at once does not start the count again', async () => {
	vi.useFakeTimers();
	live200();
	const close = connectDrift(mkES);
	FakeES.made[0].onopen?.();
	refuse(FakeES.made[0]);
	for (const s of [5, 15, 30, 60, 120]) {
		await vi.advanceTimersByTimeAsync(s * 1000);
		last().onopen?.();
		refuse(last());
	}
	await vi.advanceTimersByTimeAsync(600_000);
	expect(FakeES.made.length).toBe(6);
	expect(get(live)).toBe('stopped');
	close();
	vi.useRealTimers();
});

it('a stream that stayed open for a minute starts the count again', async () => {
	vi.useFakeTimers();
	live200();
	const close = connectDrift(mkES);
	refuse(FakeES.made[0]);
	for (const s of [5, 15, 30, 60]) {
		await vi.advanceTimersByTimeAsync(s * 1000);
		refuse(last());
	}
	await vi.advanceTimersByTimeAsync(120_000);
	last().onopen?.();
	await vi.advanceTimersByTimeAsync(60_000);
	refuse(last());
	const n = FakeES.made.length;
	await vi.advanceTimersByTimeAsync(5000);
	expect(FakeES.made.length).toBe(n + 1);
	expect(get(live)).toBe('ok');
	close();
	vi.useRealTimers();
});

it('close cancels a pending retry', async () => {
	vi.useFakeTimers();
	live200();
	const close = connectDrift(mkES);
	refuse(FakeES.made[0]);
	await vi.advanceTimersByTimeAsync(0);
	close();
	await vi.advanceTimersByTimeAsync(600_000);
	expect(FakeES.made.length).toBe(1);
	expect(get(live)).toBe('ok');
	vi.useRealTimers();
});

it('the online event reconnects at once', async () => {
	vi.useFakeTimers();
	live200();
	const close = connectDrift(mkES);
	refuse(FakeES.made[0]);
	await vi.advanceTimersByTimeAsync(0);
	window.dispatchEvent(new Event('online'));
	expect(FakeES.made.length).toBe(2);
	close();
	window.dispatchEvent(new Event('online'));
	expect(FakeES.made.length).toBe(2);
	vi.useRealTimers();
});

it('a session read that fails still retries', async () => {
	vi.useFakeTimers();
	GET.mockImplementation((p: string) => (p === '/v1/session' ? Promise.reject(new Error('offline')) : Promise.resolve({ data: { current: cur } })));
	const close = connectDrift(mkES);
	refuse(FakeES.made[0]);
	await vi.advanceTimersByTimeAsync(5000);
	expect(FakeES.made.length).toBe(2);
	close();
	vi.useRealTimers();
});

it('an expired session is not retried', async () => {
	vi.useFakeTimers();
	GET.mockImplementation((p: string) => Promise.resolve(p === '/v1/session' ? { response: { status: 401 } } : { data: { current: cur } }));
	const close = connectDrift(mkES);
	const got: string[] = [];
	const off = onSessionEnded((r) => got.push(r));
	refuse(FakeES.made[0]);
	await vi.advanceTimersByTimeAsync(600_000);
	expect(got).toEqual(['expired']);
	expect(FakeES.made.length).toBe(1);
	close();
	off();
	vi.useRealTimers();
});

it('a transient error leaves the stream to the browser', () => {
	const close = connectDrift(mkES);
	const es = FakeES.made[0];
	es.readyState = 0;
	es.onerror?.();
	expect(es.closed).toBe(false);
	expect(GET).not.toHaveBeenCalledWith('/v1/session');
	close();
});

it('a failure stored while the stream was down reaches the band after the reopen', async () => {
	const ev = await import('./events');
	ev.resetEvents();
	GET.mockReset();
	GET.mockResolvedValue({ data: { current: cur, items: [], next: '', subscriber: {} }, response: { ok: true } });
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	es.onopen?.();
	await vi.waitFor(() => expect(GET.mock.calls.filter(isBaseline)).toHaveLength(1));
	await new Promise((r) => setTimeout(r, 0));
	const failure = { seq: 1, id: 'e1', type: 'ddns-failure', time: '2026-12-10T10:00:00Z', ip: '', mac: '', name: '', line: '', detail: {} };
	GET.mockResolvedValue({ data: { current: cur, items: [failure], next: '', subscriber: {} }, response: { ok: true } });
	es.onopen?.();
	await vi.waitFor(() => expect(get(ev.ddns)?.count).toBe(1));
	close();
});

it('a session check answered after a new login is ignored', async () => {
	vi.useFakeTimers();
	let answer!: (v: unknown) => void;
	let firstCheck = true;
	GET.mockImplementation((p: string) => {
		if (p !== '/v1/session') return Promise.resolve({ data: { current: cur } });
		if (firstCheck) {
			firstCheck = false;
			return new Promise((r) => (answer = r));
		}
		return Promise.resolve({ response: { status: 200 } });
	});
	const close = connectDrift(mkES);
	const got: string[] = [];
	const off = onSessionEnded((r) => got.push(r));
	refuse(FakeES.made[0]); // its session check hangs
	close(); // logged out
	const close2 = connectDrift(mkES); // logged in again
	expect(FakeES.made.length).toBe(2);
	answer({ response: { status: 401 } }); // the old check answers late
	await vi.advanceTimersByTimeAsync(0);
	expect(got).toEqual([]);
	refuse(FakeES.made[1]);
	await vi.advanceTimersByTimeAsync(5000);
	expect(FakeES.made.length).toBe(3);
	expect(got).toEqual([]);
	close2();
	off();
	vi.useRealTimers();
});

it('an older drift answer does not replace a newer one', async () => {
	const rel: ((v: unknown) => void)[] = [];
	GET.mockImplementation((path: string) => (path === '/v1/drift' ? new Promise((r) => rel.push(r)) : Promise.resolve({ data: { lines: [] } })));
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const es = FakeES.made[0];
	es.fire('drift', { id: 'a', kind: 'drift', detected_at: 'x' });
	es.fire('drift', { id: 'b', kind: 'clear', detected_at: 'x' });
	await vi.waitFor(() => expect(rel).toHaveLength(2));
	rel[1]({ data: { current: { ...cur, id: 'b', kind: 'clear' } } });
	await vi.waitFor(() => expect(get(drift)?.id).toBe('b'));
	rel[0]({ data: { current: { ...cur, id: 'a', kind: 'drift' } } });
	await new Promise((r) => setTimeout(r, 10));
	expect(get(drift)?.id).toBe('b');
	close();
});

it('a failed drift read is no unhandled rejection', async () => {
	const seen: unknown[] = [];
	const h = (e: unknown) => seen.push(e);
	process.on('unhandledRejection', h);
	GET.mockImplementation((path: string) => (path === '/v1/drift' ? Promise.reject(new TypeError('Failed to fetch')) : Promise.resolve({ data: { lines: [] } })));
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	FakeES.made[0].fire('drift', { id: 'a', kind: 'drift', detected_at: 'x' });
	await new Promise((r) => setTimeout(r, 20));
	process.off('unhandledRejection', h);
	expect(seen).toEqual([]);
	close();
});

it('a draft event and every (re)open read the draft again', async () => {
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	const drafts = () => GET.mock.calls.filter((c) => c[0] === '/v1/draft').length;
	FakeES.made[0].onopen?.();
	expect(drafts()).toBe(1);
	GET.mockResolvedValue({ data: { head: 'h2', base: 'b', changes: [{}], warnings: [] } });
	FakeES.made[0].fire('draft', {});
	expect(drafts()).toBe(2);
	await vi.waitFor(() => expect(get(draft)).toEqual({ changes: 1, warnings: 0, key: 'b/h2' }));
	close();
});
