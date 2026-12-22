import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../../lib/testing';
const goto = vi.fn();
const st = vi.hoisted(() => ({ page: { params: { id: 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311' } as Record<string, string>, url: new URL('http://x/pools/pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311') } }));
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => st);
import New from './new/+page.svelte';
import Pool from './[id]/[tab]/+page.svelte';
import { batch, clear, queue } from '../../../lib/stores/batch';
import { get } from 'svelte/store';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
const CL1 = 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const CL2 = 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8331';
const FP1 = 'failover-peer=01a2421f-1f6d-7173-ac8f-e711a9bf8340';
const FP2 = 'failover-peer=01a2421f-1f6d-7173-ac8f-e711a9bf8341';
const NEWPL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8313';
const pool = {
	id: PL,
	key: '192.168.35.10-192.168.35.20',
	subnet: SN,
	subnet_label: '10.5.0.0_24',
	ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }],
	permits: [{ permit: 'allow', members_of: CL1, class_name: 'x' }],
	failover_peer: FP1,
	failover_peer_name: 'peer1',
	options: [],
	statements: [],
	comments: [],
	parent: SN,
	other: []
};
const sn = { id: SN, key: '10.5.0.0_24', network: '10.5.0.0/24', options: [], statements: [], pools: [], comments: [], parent: 'global', other: [] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };
const PP = `/v1/pools/${PL}`;

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		// openapi-fetch percent-encodes the "=" of an id in a path value; the server decodes it.
		const c = { method: req.method, path: decodeURIComponent(u.pathname), ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === `/v1/subnets/${SN}`) return Response.json(sn);
		if (c.method === 'GET' && c.path === PP) return Response.json(pool);
		if (c.method === 'GET' && c.path === '/v1/classes') return Response.json({ classes: [{ id: CL1, name: 'x' }, { id: CL2, name: 'y' }] });
		if (c.method === 'GET' && c.path === '/v1/failover-peers') return Response.json({ failover_peers: [{ id: FP1, name: 'peer1' }, { id: FP2, name: 'peer2' }] });
		if (c.method === 'POST' && c.path === '/v1/ids') return Response.json({ id: NEWPL });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
const sent = (calls: Call[], m: string, path?: string) => vi.waitFor(() => expect(calls.some((c) => c.method === m && (!path || c.path === path))).toBe(true)).then(() => calls.find((c) => c.method === m && (!path || c.path === path))!);
const at = (path: string, params: Record<string, string> = {}) => {
	st.page.url = new URL(`http://x${path}`);
	st.page.params = params;
};
beforeEach(() => {
	clear();
	goto.mockReset();
	at(`/network/pools/${PL}/general`, { id: PL, tab: 'general' });
});
afterEach(() => vi.unstubAllGlobals());

it('pool page: ranges, permits, failover peer filled; PATCH sends only changed whole lists', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...pool, ...written }) : undefined));
	render(Pool);
	expect(await screen.findByDisplayValue('192.168.35.10')).toBeInTheDocument();
	expect(screen.getByLabelText('Permit 1 verb')).toHaveValue('allow');
	expect(screen.getByLabelText('Permit 1 kind')).toHaveValue('class');
	await vi.waitFor(() => expect(screen.getByLabelText('Permit 1 class')).toHaveValue(CL1));
	await vi.waitFor(() => expect(screen.getByLabelText('Failover peer')).toHaveValue(FP1));
	await fireEvent.change(screen.getByLabelText('Permit 1 kind'), { target: { value: 'other' } });
	await fireEvent.input(screen.getByLabelText('Permit 1 text'), { target: { value: ' unknown-clients ' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add permit' }));
	await fireEvent.change(screen.getByLabelText('Permit 2 verb'), { target: { value: 'deny' } });
	await fireEvent.change(screen.getByLabelText('Permit 2 kind'), { target: { value: 'other' } });
	await fireEvent.input(screen.getByLabelText('Permit 2 text'), { target: { value: 'known-clients' } });
	await fireEvent.change(screen.getByLabelText('Failover peer'), { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: '+ Range' }));
	const lows = screen.getAllByLabelText('Low');
	await fireEvent.input(lows[1], { target: { value: '192.168.35.30' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	const p = await sent(calls, 'PATCH');
	expect(p.path).toBe(PP);
	expect(p.body).toEqual({
		ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }, { low: '192.168.35.30' }],
		permits: [{ permit: 'allow', text: 'unknown-clients' }, { permit: 'deny', text: 'known-clients' }],
		failover_peer: null
	});
});

it('pool: a class permit sends the class id (members_of), the failover peer select sends the peer id', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...pool, ...written }) : undefined));
	render(Pool);
	await vi.waitFor(() => expect(screen.getByLabelText('Permit 1 class')).toHaveValue(CL1));
	await fireEvent.change(screen.getByLabelText('Permit 1 class'), { target: { value: CL2 } });
	await fireEvent.change(screen.getByLabelText('Permit 1 verb'), { target: { value: 'deny' } });
	await vi.waitFor(() => expect(screen.getByRole('option', { name: 'peer2' })).toBeInTheDocument());
	await fireEvent.change(screen.getByLabelText('Failover peer'), { target: { value: FP2 } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	const p = await sent(calls, 'PATCH');
	expect(p.body).toEqual({ permits: [{ permit: 'deny', members_of: CL2 }], failover_peer: FP2 });
	expect(JSON.stringify(p.body)).not.toContain('class_name');
});

it('pool: a permit or peer whose name has no declaration shows its name with a not declared note', async () => {
	mock(() => undefined);
	const ghost = { ...pool, permits: [{ permit: 'allow', members_of: null, class_name: 'ghost' }, { permit: 'deny', text: 'unknown-clients' }], failover_peer: null, failover_peer_name: 'nope' };
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'POST' && path === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === PP) return Response.json(ghost);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/subnets/${SN}`) return Response.json(sn);
		if (path === '/v1/classes') return Response.json({ classes: [{ id: CL1, name: 'x' }] });
		if (path === '/v1/failover-peers') return Response.json({ failover_peers: [{ id: FP1, name: 'peer1' }] });
		return new Response(null, { status: 500 });
	});
	render(Pool);
	expect(await screen.findByText('ghost: not declared')).toBeInTheDocument();
	expect(screen.getByText('nope: not declared')).toBeInTheDocument();
});

it('pool: remove a range row; 422 on ranges shows under Ranges', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ title: 'invalid', errors: [{ path: 'ranges', code: 'x', message: 'S-pool-no-range: needs one' }] }, { status: 422 }) : undefined));
	render(Pool);
	await fireEvent.click(await screen.findByRole('button', { name: 'Remove range 1' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	const msg = await screen.findByText('S-pool-no-range: needs one');
	expect(msg.closest('.field')).toBeTruthy();
});

it('pool: queued ops and delete use the pool id path; Delete returns to the pool\'s subnet', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json(written) : undefined));
	render(Pool);
	await vi.waitFor(() => expect(screen.getByRole('option', { name: 'peer2' })).toBeInTheDocument());
	await fireEvent.change(await screen.findByLabelText('Failover peer'), { target: { value: FP2 } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	await checked();
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: PP, body: { failover_peer: FP2 }, form: `/network/pools/${PL}/general` },
		{ method: 'DELETE', path: PP }
	]);
	await fireEvent.click(screen.getByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	const d = await sent(calls, 'DELETE');
	expect(d.path).toBe(PP);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/network/subnets/${SN}/general`));
});

it('pool page: crumb is Subnets > subnet label > pool key; a changed first range stays on the page', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...pool, key: '192.168.35.11-192.168.35.20', ...written }) : undefined));
	render(Pool);
	expect(await screen.findByRole('link', { name: '10.5.0.0_24' })).toHaveAttribute('href', `/network/subnets/${SN}/general`);
	expect(screen.getByRole('link', { name: 'Subnets' })).toHaveAttribute('href', '/network/subnets');
	expect(screen.getByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeInTheDocument();
	await fireEvent.input(screen.getByDisplayValue('192.168.35.10'), { target: { value: '192.168.35.11' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await sent(calls, 'PATCH', PP);
	await vi.waitFor(() => expect(screen.getByRole('heading', { name: '192.168.35.11-192.168.35.20' })).toBeInTheDocument());
	expect(goto).not.toHaveBeenCalled();
});

it('new pool: the subnet comes from ?subnet= (shown by its label); the id is had on open; create posts it flat and opens the pool', async () => {
	at(`/network/pools/new?subnet=${SN}`);
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/pools' ? Response.json({ ...pool, ...written }) : undefined));
	render(New);
	expect(await screen.findByRole('link', { name: '10.5.0.0_24' })).toHaveAttribute('href', `/network/subnets/${SN}/general`);
	await fireEvent.input(screen.getByLabelText('Low'), { target: { value: '192.168.35.10' } });
	await fireEvent.input(screen.getByLabelText('High'), { target: { value: '192.168.35.20' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	const p = await sent(calls, 'POST', '/v1/pools');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ subnet: SN, ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }] });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/network/pools/${PL}/general`));
});

it('new pool: Add to batch queues the create with the id and the subnet id, and opens the pool', async () => {
	at(`/network/pools/new?subnet=${SN}`);
	mock(() => undefined);
	render(New);
	await fireEvent.input(screen.getByLabelText('Low'), { target: { value: '192.168.35.10' } });
	await fireEvent.input(screen.getByLabelText('High'), { target: { value: '192.168.35.20' } });
	const add = screen.getByRole('button', { name: 'Add to batch' });
	await vi.waitFor(() => expect(add).toBeEnabled());
	await fireEvent.click(add);
	await checked();
	expect(get(batch)[0]).toEqual({ method: 'POST', path: '/v1/pools', body: { ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }], subnet: SN, id: NEWPL }, form: `/network/pools/new?subnet=${SN}` });
	expect(goto).toHaveBeenCalledWith(`/network/pools/${NEWPL}/general`);
});

it('a queued pool create with this id: the page says it exists only in the batch', async () => {
	at(`/network/pools/${NEWPL}/general`, { id: NEWPL, tab: 'general' });
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'POST' && path === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/pools/${NEWPL}`) return Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } });
		if (path === '/v1/failover-peers') return Response.json({ failover_peers: [{ id: FP2, name: 'peer2' }] });
		return new Response(null, { status: 500 });
	});
	queue({ method: 'POST', path: '/v1/subnets', body: { id: SN, network: '10.5.0.0/24' }, form: '/network/subnets/new' });
	queue({ method: 'POST', path: '/v1/pools', body: { id: NEWPL, subnet: SN, ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }] }, form: `/network/pools/new?subnet=${SN}` });
	render(Pool);
	expect(await screen.findByText(/exists only in the batch \(step 2\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeInTheDocument();
	expect(screen.getByRole('link', { name: '10.5.0.0/24' })).toHaveAttribute('href', `/network/subnets/${SN}/general`);
	expect(screen.queryByText('not found')).not.toBeInTheDocument();
	await vi.waitFor(() => expect(screen.getByRole('option', { name: 'peer2' })).toBeInTheDocument());
	await fireEvent.change(screen.getByLabelText('Failover peer'), { target: { value: FP2 } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[2]).toEqual({ method: 'PATCH', path: `/v1/pools/${NEWPL}`, body: { failover_peer: FP2 }, form: `/network/pools/${NEWPL}/general` });
});
