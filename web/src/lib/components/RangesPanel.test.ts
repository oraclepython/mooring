import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import RangesPanel from './RangesPanel.svelte';
import { batch, clear, queue } from '../stores/batch';
import { draft } from '../stores/draft';

const driftListeners = new Set<(s: unknown) => void>();
vi.mock('../stores/drift', () => ({
	onDrift: (f: (s: unknown) => void) => {
		driftListeners.add(f);
		return () => driftListeners.delete(f);
	}
}));
const emitDrift = () => driftListeners.forEach((f) => f(null));

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
const PROFILE = '/v1/profile/subnets/' + SN;

let checks: { operations: { method: string; path: string; body: any }[]; step: number }[] = [];
function mock(o: { profile?: boolean; rangesStatus?: number; poolsStatus?: number; draftEtag?: () => string; ranges?: object | null; pools?: any[]; check?: () => Response } = {}) {
	const { profile = true, ranges = { static_range: '192.168.40.2-192.168.40.19', reservation_range: '192.168.40.20-192.168.40.99' }, pools } = o;
	const pl = pools ?? [{ id: PL, key: '192.168.40.151', ranges: [{ low: '192.168.40.151', high: '192.168.40.200', dynamic_bootp: false }] }];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const key = `${req.method} ${decodeURIComponent(u.pathname)}`;
		if (key === 'GET /v1/profile') return profile ? Response.json({ name: 'ns10' }) : new Response(null, { status: 404 });
		if (key === 'GET ' + PROFILE && o.rangesStatus) return new Response(null, { status: o.rangesStatus });
		if (key === 'GET /v1/pools' && o.poolsStatus) return new Response(null, { status: o.poolsStatus });
		if (key === 'GET ' + PROFILE) return ranges ? Response.json({ subnet: SN, ...ranges }) : new Response(null, { status: 404 });
		if (key === 'GET /v1/pools') return Response.json({ pools: pl });
		if (key === 'GET /v1/draft') return Response.json({}, { headers: { ETag: o.draftEtag ? o.draftEtag() : '"d1"' } });
		if (key === 'POST /v1/draft/batch/check') {
			const b = await req.json();
			checks.push(b);
			return o.check ? o.check() : Response.json({ step: b.step, warnings: [] });
		}
		return new Response(null, { status: 500 });
	});
}
const props = { subnetId: SN, network: '192.168.40.0/24' };
const set = (label: string, value: string) => fireEvent.input(screen.getByLabelText(label), { target: { value } });
const stageBtn = (kind: string) => fireEvent.click(screen.getByRole('button', { name: `Stage ${kind}` }));

beforeEach(() => {
	clear();
	checks = [];
});
afterEach(() => vi.unstubAllGlobals());

it('shows Static, Reservation and pool rows with draft values', async () => {
	mock();
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	expect(screen.getByLabelText('Static high')).toHaveValue('192.168.40.19');
	expect(screen.getByLabelText('Reservation low')).toHaveValue('192.168.40.20');
	expect(await screen.findByLabelText('Pool 192.168.40.151 · range #0 high')).toHaveValue('192.168.40.200');
});

it('without a profile only pool rows', async () => {
	mock({ profile: false });
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Pool 192.168.40.151 · range #0 low')).toBeInTheDocument());
	expect(screen.queryByLabelText('Static low')).not.toBeInTheDocument();
	expect(screen.queryByLabelText('Reservation low')).not.toBeInTheDocument();
});

it('Stage Reservation sends both ranges and queues', async () => {
	mock();
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	await set('Reservation low', '192.168.40.20');
	await set('Reservation high', '192.168.40.111');
	await stageBtn('Reservation');
	await waitFor(() => expect(get(batch)).toHaveLength(1));
	expect(checks[0].operations[0]).toMatchObject({ method: 'PUT', path: PROFILE, body: { static_range: '192.168.40.2-192.168.40.19', reservation_range: '192.168.40.20-192.168.40.111' } });
});

it('Stage Static then Reservation leaves one PUT with both new values', async () => {
	mock();
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	await set('Static high', '192.168.40.30');
	await stageBtn('Static');
	await waitFor(() => expect(get(batch)).toHaveLength(1));
	await set('Reservation high', '192.168.40.111');
	await stageBtn('Reservation');
	await waitFor(() => expect(checks).toHaveLength(2));
	await waitFor(() => expect((get(batch)[0].body as any).reservation_range).toBe('192.168.40.20-192.168.40.111'));
	expect(get(batch)).toHaveLength(1);
	expect(get(batch)[0].body).toEqual({ static_range: '192.168.40.2-192.168.40.30', reservation_range: '192.168.40.20-192.168.40.111' });
});

it('Stage pool range #1 sends the whole list and keeps dynamic_bootp', async () => {
	mock({ pools: [{ id: PL, key: 'p', ranges: [{ low: '192.168.40.151', high: '192.168.40.160', dynamic_bootp: false }, { low: '192.168.40.170', high: '192.168.40.180', dynamic_bootp: true }] }] });
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Pool p · range #1 high')).toBeInTheDocument());
	await set('Pool p · range #1 high', '192.168.40.190');
	await stageBtn('Pool p · range #1');
	await waitFor(() => expect(get(batch)).toHaveLength(1));
	expect(checks[0].operations[0]).toMatchObject({
		method: 'PATCH',
		path: '/v1/pools/' + PL,
		body: { ranges: [{ low: '192.168.40.151', high: '192.168.40.160', dynamic_bootp: false }, { low: '192.168.40.170', high: '192.168.40.190', dynamic_bootp: true }] }
	});
});

it('a refusal shows under the row and queues nothing', async () => {
	mock({
		check: () =>
			Response.json({ status: 422, title: 'x', errors: [{ path: 'operations[0].ranges[0]', code: 'range_broadcast_address', message: 'range includes the broadcast address' }] }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } })
	});
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Pool 192.168.40.151 · range #0 high')).toBeInTheDocument());
	await set('Pool 192.168.40.151 · range #0 high', '192.168.40.255');
	await stageBtn('Pool 192.168.40.151 · range #0');
	expect(await screen.findByText('range includes the broadcast address')).toBeInTheDocument();
	expect(get(batch)).toHaveLength(0);
});

it('a thrown Stage shows on the row', async () => {
	mock({
		check: () => {
			throw new TypeError('Failed to fetch');
		}
	});
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Pool 192.168.40.151 · range #0 high')).toBeInTheDocument());
	await set('Pool 192.168.40.151 · range #0 high', '192.168.40.255');
	await stageBtn('Pool 192.168.40.151 · range #0');
	expect(await screen.findByText(/nothing was queued/)).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Stage Pool 192.168.40.151 · range #0' })).toBeEnabled();
});

it('a queued step supplies the value and a marker', async () => {
	mock();
	queue({ method: 'PUT', path: PROFILE, body: { static_range: '192.168.40.2-192.168.40.25', reservation_range: '192.168.40.30-192.168.40.99' }, form: '/subnets/' + SN });
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static high')).toHaveValue('192.168.40.25'));
	expect(screen.getAllByText('staged · step 1').length).toBeGreaterThan(0);
});

it('has no Apply button', async () => {
	mock();
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toBeInTheDocument());
	expect(screen.queryByRole('button', { name: /apply/i })).not.toBeInTheDocument();
});

it('sends a half-empty range as typed and shows the backend refusal', async () => {
	mock({
		check: () =>
			Response.json({ status: 422, title: 'x', errors: [{ path: 'operations[0].static_range', code: 'invalid_range', message: 'static_range is not a valid range' }] }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } })
	});
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	await set('Static high', '');
	await stageBtn('Static');
	expect(await screen.findByText('static_range is not a valid range')).toBeInTheDocument();
	expect(checks[0].operations[0].body.static_range).toBe('192.168.40.2-');
	expect(get(batch)).toHaveLength(0);
});

it('a failing ranges GET shows a load error, disables Stage and sends no check', async () => {
	mock({ rangesStatus: 500 });
	render(RangesPanel, props);
	expect(await screen.findByText('The ranges could not be read; reload')).toBeInTheDocument();
	for (const b of screen.queryAllByRole('button', { name: /^Stage / })) expect(b).toBeDisabled();
	expect(screen.queryByLabelText('Static low')).not.toBeInTheDocument();
	expect(checks).toHaveLength(0);
});

it('a failing pools GET shows a load error and disables Stage', async () => {
	mock({ poolsStatus: 500 });
	render(RangesPanel, props);
	expect(await screen.findByText('The ranges could not be read; reload')).toBeInTheDocument();
	for (const b of screen.queryAllByRole('button', { name: /^Stage / })) expect(b).toBeDisabled();
	expect(checks).toHaveLength(0);
});

it('Stage sends the If-Match read at load, not a later draft ETag', async () => {
	let n = 0;
	mock({ draftEtag: () => (n++ === 0 ? '"load"' : '"later"') });
	let sent: string | null = null;
	const inner = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'POST') sent = req.headers.get('If-Match');
		return inner(req);
	});
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	await set('Static high', '192.168.40.30');
	await stageBtn('Static');
	await waitFor(() => expect(get(batch)).toHaveLength(1));
	expect(sent).toBe('"load"');
});

it('renders no row before the GETs resolve', async () => {
	mock();
	const inner = globalThis.fetch;
	let release!: () => void;
	const gate = new Promise<void>((r) => (release = r));
	vi.stubGlobal('fetch', async (req: Request) => {
		if (new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname === '/v1/pools') await gate;
		return inner(req);
	});
	render(RangesPanel, props);
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByLabelText('Static low')).not.toBeInTheDocument();
	expect(screen.queryByRole('button', { name: /^Stage / })).not.toBeInTheDocument();
	release();
	await waitFor(() => expect(screen.getByLabelText('Static low')).toBeInTheDocument());
});

it('while a Stage is in flight every Stage button is disabled; then both values land in one PUT', async () => {
	mock();
	const inner = globalThis.fetch;
	let release!: () => void;
	const gate = new Promise<void>((r) => (release = r));
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'POST') await gate;
		return inner(req);
	});
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	await set('Static high', '192.168.40.30');
	await set('Reservation high', '192.168.40.111');
	await stageBtn('Static');
	await waitFor(() => expect(screen.getByRole('button', { name: 'Stage Reservation' })).toBeDisabled());
	release();
	await waitFor(() => expect(get(batch)).toHaveLength(1));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Stage Reservation' })).toBeEnabled());
	await stageBtn('Reservation');
	await waitFor(() => expect((get(batch)[0].body as any).reservation_range).toBe('192.168.40.20-192.168.40.111'));
	expect(get(batch)).toHaveLength(1);
	expect(get(batch)[0].body).toEqual({ static_range: '192.168.40.2-192.168.40.30', reservation_range: '192.168.40.20-192.168.40.111' });
});

const rangeGets = (n: { v: number }) => {
	const orig = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'GET' && new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname === '/v1/pools') n.v++;
		return orig(req);
	});
};

it('a drift event reloads the panel', async () => {
	mock();
	const n = { v: 0 };
	rangeGets(n);
	render(RangesPanel, props);
	await waitFor(() => expect(n.v).toBe(1));
	emitDrift();
	await waitFor(() => expect(n.v).toBe(2));
});

it('a change of the draft numbers reloads the panel', async () => {
	mock();
	const n = { v: 0 };
	rangeGets(n);
	draft.set({ changes: 0, warnings: 0 });
	render(RangesPanel, props);
	await waitFor(() => expect(n.v).toBe(1));
	draft.set({ changes: 1, warnings: 0 });
	await waitFor(() => expect(n.v).toBe(2));
});

it('a drift event during staging waits for the stage, then reloads once', async () => {
	let release!: () => void;
	const gate = new Promise<void>((r) => (release = r));
	mock({ check: () => Response.json({ step: 1, warnings: [] }) });
	const base = globalThis.fetch;
	const n = { v: 0 };
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (req.method === 'GET' && u.pathname === '/v1/pools') n.v++;
		if (u.pathname === '/v1/draft/batch/check') await gate;
		return base(req);
	});
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	expect(n.v).toBe(1);
	await stageBtn('Static');
	emitDrift();
	emitDrift();
	await new Promise((r) => setTimeout(r, 30));
	expect(n.v).toBe(1);
	release();
	await waitFor(() => expect(n.v).toBe(2));
	await new Promise((r) => setTimeout(r, 30));
	expect(n.v).toBe(2);
});

it('no reload after the panel is destroyed', async () => {
	mock();
	const n = { v: 0 };
	rangeGets(n);
	const { unmount } = render(RangesPanel, props);
	await waitFor(() => expect(n.v).toBe(1));
	unmount();
	emitDrift();
	draft.set({ changes: 9, warnings: 9 });
	await new Promise((r) => setTimeout(r, 30));
	expect(n.v).toBe(1);
	expect(driftListeners.size).toBe(0);
});

it('overlapping loads answered out of order keep the newer data and etag', async () => {
	let calls = 0;
	let releaseOld!: () => void;
	const oldGate = new Promise<void>((r) => (releaseOld = r));
	let ifMatch = '';
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const key = `${req.method} ${decodeURIComponent(u.pathname)}`;
		if (key === 'GET /v1/draft') {
			const mine = ++calls;
			if (mine === 1) await oldGate;
			return Response.json({}, { headers: { ETag: mine === 1 ? '"old"' : '"new"' } });
		}
		if (key === 'GET /v1/profile') return Response.json({ name: 'ns10' });
		if (key === 'GET ' + PROFILE) return Response.json({ subnet: SN, static_range: '192.168.40.2-192.168.40.19', reservation_range: '192.168.40.20-192.168.40.99' });
		if (key === 'GET /v1/pools') {
			const k = calls === 1 ? 'OLDPOOL' : 'NEWPOOL';
			return Response.json({ pools: [{ id: PL, key: k, ranges: [{ low: '192.168.40.151', high: '192.168.40.200' }] }] });
		}
		if (key === 'POST /v1/draft/batch/check') {
			ifMatch = req.headers.get('If-Match') ?? '';
			return Response.json({ step: 1, warnings: [] });
		}
		return new Response(null, { status: 500 });
	});
	render(RangesPanel, props);
	await waitFor(() => expect(calls).toBe(1));
	emitDrift();
	expect(await screen.findByText('Pool NEWPOOL · range #0')).toBeInTheDocument();
	releaseOld();
	await new Promise((r) => setTimeout(r, 50));
	expect(screen.queryByText('Pool OLDPOOL · range #0')).toBeNull();
	await stageBtn('Static');
	await waitFor(() => expect(ifMatch).toBe('"new"'));
});

it('a refresh keeps the table and the focus', async () => {
	mock();
	render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toHaveValue('192.168.40.2'));
	const inner = globalThis.fetch;
	let release!: () => void;
	const gate = new Promise<void>((r) => (release = r));
	vi.stubGlobal('fetch', async (req: Request) => {
		if (new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname === '/v1/pools') await gate;
		return inner(req);
	});
	const input = screen.getByLabelText('Static low') as HTMLInputElement;
	input.focus();
	emitDrift();
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.getByLabelText('Static low')).toBe(input);
	expect(document.body.contains(input)).toBe(true);
	expect(document.activeElement).toBe(input);
	expect(screen.getByRole('button', { name: 'Stage Static' })).toBeEnabled();
	release();
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.getByLabelText('Static low')).toBe(input);
	expect(document.activeElement).toBe(input);
});

it('another subnet shows no rows of the first while loading', async () => {
	mock();
	const { rerender } = render(RangesPanel, props);
	await waitFor(() => expect(screen.getByLabelText('Static low')).toBeInTheDocument());
	const inner = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname === '/v1/pools') await new Promise(() => {});
		return inner(req);
	});
	await rerender({ subnetId: 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8399', network: '192.168.41.0/24' });
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByLabelText('Static low')).not.toBeInTheDocument();
});
