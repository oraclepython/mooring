import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
const params = vi.hoisted(() => ({ net: '10.5.0.0_24', range: '192.168.35.10-192.168.35.20' }));
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => ({ page: { params, url: new URL('http://x/subnets') } }));
import List from './+page.svelte';
import New from './new/+page.svelte';
import Entity from './[net]/+page.svelte';
import NewPool from './[net]/pools/new/+page.svelte';
import Pool from './[net]/pools/[range]/+page.svelte';
import { batch, clear } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const sn = { network: '10.5.0.0/24', options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }], statements: [], pools: ['192.168.35.10-192.168.35.20'], comments: [], parent: 'global', other: [{ kind: 'include', text: 'include "x";' }] };
const pool = {
	key: '192.168.35.10-192.168.35.20',
	subnet: '10.5.0.0_24',
	ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }],
	permits: ['allow members of "x"'],
	failover_peer: 'peer1',
	options: [],
	statements: [],
	comments: [],
	parent: 'subnet:10.5.0.0_24',
	other: []
};
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };
const SP = '/v1/subnets/10.5.0.0_24';
const PP = `${SP}/pools/192.168.35.10-192.168.35.20`;

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/subnets') return Response.json({ subnets: [sn] });
		if (c.method === 'GET' && c.path === SP) return Response.json(sn);
		if (c.method === 'GET' && c.path === PP) return Response.json(pool);
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
const sent = (calls: Call[], m: string) => vi.waitFor(() => expect(calls.some((c) => c.method === m)).toBe(true)).then(() => calls.find((c) => c.method === m)!);
beforeEach(() => {
	clear();
	goto.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('list shows subnets linking by encoded key, and + Subnet', async () => {
	mock(() => undefined);
	render(List);
	const a = await screen.findByRole('link', { name: '10.5.0.0/24' });
	expect(a).toHaveAttribute('href', '/subnets/10.5.0.0_24');
	expect(screen.getByRole('link', { name: '+ Subnet' })).toHaveAttribute('href', '/subnets/new');
});

it('create posts network and parent; success goes to the subnet page', async () => {
	const calls = mock((c) => (c.method === 'POST' ? Response.json({ ...sn, ...written }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Network (CIDR)'), { target: { value: '10.5.0.0/24' } });
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'shared-network:lan' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	const p = await sent(calls, 'POST');
	expect(p.path).toBe('/v1/subnets');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ network: '10.5.0.0/24', parent: 'shared-network:lan' });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/subnets/10.5.0.0_24'));
});

it('create 422 on network shows under the field; Add to batch queues POST', async () => {
	mock((c) => (c.method === 'POST' ? Response.json({ title: 'invalid', errors: [{ path: 'network', code: 'x', message: 'S-subnet-overlap: overlaps' }] }, { status: 422 }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Network (CIDR)'), { target: { value: '10.5.0.0/24' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	const msg = await screen.findByText('S-subnet-overlap: overlaps');
	expect(msg.closest('.field')).toContainElement(screen.getByLabelText('Network (CIDR)'));
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)[0]).toEqual({ method: 'POST', path: '/v1/subnets', body: { network: '10.5.0.0/24' }, form: '/subnets/new' });
});

it('subnet page: network read-only, pools link, + Pool, other', async () => {
	mock(() => undefined);
	render(Entity);
	expect(await screen.findByRole('heading', { name: '10.5.0.0/24' })).toBeInTheDocument();
	expect(screen.queryByLabelText('Network (CIDR)')).not.toBeInTheDocument();
	expect(screen.getByRole('link', { name: '192.168.35.10-192.168.35.20' })).toHaveAttribute('href', '/subnets/10.5.0.0_24/pools/192.168.35.10-192.168.35.20');
	expect(screen.getByRole('link', { name: '+ Pool' })).toHaveAttribute('href', '/subnets/10.5.0.0_24/pools/new');
	expect(screen.getByText('Not edited by Mooring')).toBeInTheDocument();
});

it('subnet PATCH sends only parent, with the draft ETag; Apply disabled until changed', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...sn, parent: 'shared-network:lan', ...written }) : undefined));
	render(Entity);
	const apply = await screen.findByRole('button', { name: 'Apply to draft' });
	expect(apply).toBeDisabled();
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'shared-network:lan' } });
	await fireEvent.click(apply);
	const p = await sent(calls, 'PATCH');
	expect(p.path).toBe(SP);
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ parent: 'shared-network:lan' });
});

it('subnet: queued patch, queued delete, confirmed delete', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json(written) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Parent'), { target: { value: 'group:g1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: SP, body: { parent: 'group:g1' }, form: '/subnets/10.5.0.0_24' },
		{ method: 'DELETE', path: SP }
	]);
	await fireEvent.click(screen.getByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	const d = await sent(calls, 'DELETE');
	expect(d.path).toBe(SP);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/subnets'));
});

it('subnet options write goes to the encoded subnet path', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json({ ...sn, ...written }) : undefined));
	render(Entity);
	await screen.findByText('routers');
	await fireEvent.click(screen.getByRole('button', { name: /^Delete routers/ }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
	const d = await sent(calls, 'DELETE');
	expect(d.path).toBe(`${SP}/options/routers`);
});

it('warnings and effects are shown after a subnet write', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ ...sn, ...written, warnings: [{ check: 'C9', subject: 'x', message: 'careful' }], effects: [{ subject: 'x', kind: 'moved', key: 'parent', old: 'global', new: 'group:g1' }] }) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Parent'), { target: { value: 'group:g1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/careful/)).toBeInTheDocument();
	expect(screen.getByText(/global → group:g1/)).toBeInTheDocument();
});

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

it('pool: queued ops and delete use the pool path; options use pool path', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json(written) : undefined));
	render(Pool);
	await fireEvent.input(await screen.findByLabelText('Failover peer'), { target: { value: 'peer2' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: PP, body: { failover_peer: 'peer2' }, form: '/subnets/10.5.0.0_24/pools/192.168.35.10-192.168.35.20' },
		{ method: 'DELETE', path: PP }
	]);
	await fireEvent.click(screen.getByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	const d = await sent(calls, 'DELETE');
	expect(d.path).toBe(PP);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/subnets/10.5.0.0_24'));
});

it('new pool posts under the encoded subnet; queued create uses the same path', async () => {
	const calls = mock((c) => (c.method === 'POST' ? Response.json({ ...pool, ...written }) : undefined));
	render(NewPool);
	await fireEvent.input(screen.getByLabelText('Low'), { target: { value: '192.168.35.10' } });
	await fireEvent.input(screen.getByLabelText('High'), { target: { value: '192.168.35.20' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)[0]).toEqual({ method: 'POST', path: `${SP}/pools`, body: { ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }] }, form: '/subnets/10.5.0.0_24/pools/new' });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	const p = await sent(calls, 'POST');
	expect(p.path).toBe(`${SP}/pools`);
	expect(p.body).toEqual({ ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }] });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/subnets/10.5.0.0_24/pools/${encodeURIComponent('192.168.35.10-192.168.35.20')}`));
});
