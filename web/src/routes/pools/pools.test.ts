import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
const st = vi.hoisted(() => ({ page: { params: { id: 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311' } as Record<string, string>, url: new URL('http://x/pools/pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311') } }));
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => st);
import New from './new/+page.svelte';
import Pool from './[id]/+page.svelte';
import { batch, clear, queue } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
const NEWPL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8313';
const pool = {
	id: PL,
	key: '192.168.35.10-192.168.35.20',
	subnet: SN,
	subnet_label: '10.5.0.0_24',
	ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }],
	permits: ['allow members of "x"'],
	failover_peer: 'peer1',
	options: [],
	statements: [],
	comments: [],
	parent: SN,
	other: []
};
const sn = { id: SN, network: '10.5.0.0/24', options: [], statements: [], pools: [], comments: [], parent: 'global', other: [] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };
const PP = `/v1/pools/${PL}`;

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
		const text = await req.text();
		// openapi-fetch percent-encodes the "=" of an id in a path value; the server decodes it.
		const c = { method: req.method, path: decodeURIComponent(u.pathname), ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === `/v1/subnets/${SN}`) return Response.json(sn);
		if (c.method === 'GET' && c.path === PP) return Response.json(pool);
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
	at(`/pools/${PL}`, { id: PL });
});
afterEach(() => vi.unstubAllGlobals());

it('pool page: ranges, permits, failover peer filled; PATCH sends only changed whole lists', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...pool, ...written }) : undefined));
	render(Pool);
	expect(await screen.findByDisplayValue('192.168.35.10')).toBeInTheDocument();
	expect(screen.getByLabelText('Permits')).toHaveValue('allow members of "x"');
	expect(screen.getByLabelText('Failover peer')).toHaveValue('peer1');
	await fireEvent.input(screen.getByLabelText('Permits'), { target: { value: 'allow unknown-clients\n\n deny known-clients ' } });
	await fireEvent.input(screen.getByLabelText('Failover peer'), { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: '+ Range' }));
	const lows = screen.getAllByLabelText('Low');
	await fireEvent.input(lows[1], { target: { value: '192.168.35.30' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	const p = await sent(calls, 'PATCH');
	expect(p.path).toBe(PP);
	expect(p.body).toEqual({
		ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }, { low: '192.168.35.30' }],
		permits: ['allow unknown-clients', 'deny known-clients'],
		failover_peer: null
	});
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
	await fireEvent.input(await screen.findByLabelText('Failover peer'), { target: { value: 'peer2' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: PP, body: { failover_peer: 'peer2' }, form: `/pools/${PL}` },
		{ method: 'DELETE', path: PP }
	]);
	await fireEvent.click(screen.getByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	const d = await sent(calls, 'DELETE');
	expect(d.path).toBe(PP);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/subnets/${SN}`));
});

it('pool page: crumb is Subnets > subnet label > pool key; a changed first range stays on the page', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...pool, key: '192.168.35.11-192.168.35.20', ...written }) : undefined));
	render(Pool);
	expect(await screen.findByRole('link', { name: '10.5.0.0_24' })).toHaveAttribute('href', `/subnets/${SN}`);
	expect(screen.getByRole('link', { name: 'Subnets' })).toHaveAttribute('href', '/subnets');
	expect(screen.getByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeInTheDocument();
	await fireEvent.input(screen.getByDisplayValue('192.168.35.10'), { target: { value: '192.168.35.11' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await sent(calls, 'PATCH', PP);
	await vi.waitFor(() => expect(screen.getByRole('heading', { name: '192.168.35.11-192.168.35.20' })).toBeInTheDocument());
	expect(goto).not.toHaveBeenCalled();
});

it('new pool: the subnet comes from ?subnet= (shown by its label); the id is had on open; create posts it flat and opens the pool', async () => {
	at(`/pools/new?subnet=${SN}`);
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/pools' ? Response.json({ ...pool, ...written }) : undefined));
	render(New);
	expect(await screen.findByRole('link', { name: '10.5.0.0_24' })).toHaveAttribute('href', `/subnets/${SN}`);
	await fireEvent.input(screen.getByLabelText('Low'), { target: { value: '192.168.35.10' } });
	await fireEvent.input(screen.getByLabelText('High'), { target: { value: '192.168.35.20' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	const p = await sent(calls, 'POST', '/v1/pools');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ subnet: SN, ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }] });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/pools/${PL}`));
});

it('new pool: Add to batch queues the create with the id and the subnet id, and opens the pool', async () => {
	at(`/pools/new?subnet=${SN}`);
	mock(() => undefined);
	render(New);
	await fireEvent.input(screen.getByLabelText('Low'), { target: { value: '192.168.35.10' } });
	await fireEvent.input(screen.getByLabelText('High'), { target: { value: '192.168.35.20' } });
	const add = screen.getByRole('button', { name: 'Add to batch' });
	await vi.waitFor(() => expect(add).toBeEnabled());
	await fireEvent.click(add);
	expect(get(batch)[0]).toEqual({ method: 'POST', path: '/v1/pools', body: { ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }], subnet: SN, id: NEWPL }, form: `/pools/new?subnet=${SN}` });
	expect(goto).toHaveBeenCalledWith(`/pools/${NEWPL}`);
});

it('a queued pool create with this id: the page says it exists only in the batch', async () => {
	at(`/pools/${NEWPL}`, { id: NEWPL });
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url, 'http://x').pathname);
		if (path === `/v1/pools/${NEWPL}`) return Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } });
		return new Response(null, { status: 500 });
	});
	queue({ method: 'POST', path: '/v1/subnets', body: { id: SN, network: '10.5.0.0/24' }, form: '/subnets/new' });
	queue({ method: 'POST', path: '/v1/pools', body: { id: NEWPL, subnet: SN, ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }] }, form: `/pools/new?subnet=${SN}` });
	render(Pool);
	expect(await screen.findByText(/exists only in the batch \(step 2\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeInTheDocument();
	expect(screen.getByRole('link', { name: '10.5.0.0_24' })).toHaveAttribute('href', `/subnets/${SN}`);
	expect(screen.queryByText('not found')).not.toBeInTheDocument();
	await fireEvent.input(screen.getByLabelText('Failover peer'), { target: { value: 'peer2' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)[2]).toEqual({ method: 'PATCH', path: `/v1/pools/${NEWPL}`, body: { failover_peer: 'peer2' }, form: `/pools/${NEWPL}` });
});
