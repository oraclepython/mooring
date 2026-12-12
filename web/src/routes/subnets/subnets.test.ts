import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../lib/testing';
const goto = vi.fn();
const params = vi.hoisted(() => ({ id: 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310' }));
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => ({ page: { params, url: new URL('http://x/subnets') } }));
import List from './+page.svelte';
import New from './new/+page.svelte';
import Entity from './[id]/+page.svelte';
import { batch, clear, queue } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const NEWSN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8312';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
const sn = { id: SN, network: '10.5.0.0/24', options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }], statements: [], pools: [{ id: PL, key: '192.168.35.10-192.168.35.20' }], comments: [], parent: 'global', other: [{ kind: 'include', text: 'include "x";' }] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };
const SP = `/v1/subnets/${SN}`;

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
		if (c.method === 'GET' && c.path === '/v1/subnets') return Response.json({ subnets: [sn] });
		if (c.method === 'GET' && c.path === SP) return Response.json(sn);
		if (c.method === 'POST' && c.path === '/v1/ids') return Response.json({ id: c.body.kind === 'subnet' ? NEWSN : PL });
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

it('list shows subnets linking by id, and + Subnet', async () => {
	mock(() => undefined);
	render(List);
	const a = await screen.findByRole('link', { name: '10.5.0.0/24' });
	expect(a).toHaveAttribute('href', `/subnets/${SN}`);
	expect(screen.getByRole('link', { name: '+ Subnet' })).toHaveAttribute('href', '/subnets/new');
});

it('create posts network and parent without an id; success goes to the subnet page by its id', async () => {
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/subnets' ? Response.json({ ...sn, ...written }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Network (CIDR)'), { target: { value: '10.5.0.0/24' } });
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'shared-network:lan' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.path === '/v1/subnets')).toBe(true));
	const p = calls.find((c) => c.path === '/v1/subnets')!;
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ network: '10.5.0.0/24', parent: 'shared-network:lan' });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/subnets/${SN}`));
});

it('create 422 on network shows under the field; Add to batch queues POST with the id the page got, and opens the subnet', async () => {
	mock((c) => (c.method === 'POST' && c.path === '/v1/subnets' ? Response.json({ title: 'invalid', errors: [{ path: 'network', code: 'x', message: 'S-subnet-overlap: overlaps' }] }, { status: 422 }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Network (CIDR)'), { target: { value: '10.5.0.0/24' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	const msg = await screen.findByText('S-subnet-overlap: overlaps');
	expect(msg.closest('.field')).toContainElement(screen.getByLabelText('Network (CIDR)'));
	const add = screen.getByRole('button', { name: 'Add to batch' });
	await vi.waitFor(() => expect(add).toBeEnabled());
	await fireEvent.click(add);
	await checked();
	expect(get(batch)[0]).toEqual({ method: 'POST', path: '/v1/subnets', body: { network: '10.5.0.0/24', id: NEWSN }, form: '/subnets/new' });
	expect(goto).toHaveBeenCalledWith(`/subnets/${NEWSN}`);
});

it('subnet page: network read-only, pools link by id, + Pool, other', async () => {
	mock(() => undefined);
	render(Entity);
	expect(await screen.findByRole('heading', { name: '10.5.0.0/24' })).toBeInTheDocument();
	expect(screen.queryByLabelText('Network (CIDR)')).not.toBeInTheDocument();
	expect(screen.getByRole('link', { name: '192.168.35.10-192.168.35.20' })).toHaveAttribute('href', `/pools/${PL}`);
	expect(screen.getByRole('link', { name: '+ Pool' })).toHaveAttribute('href', `/pools/new?subnet=${SN}`);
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
	await checked();
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	await checked();
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: SP, body: { parent: 'group:g1' }, form: `/subnets/${SN}` },
		{ method: 'DELETE', path: SP }
	]);
	await fireEvent.click(screen.getByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	const d = await sent(calls, 'DELETE');
	expect(d.path).toBe(SP);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/subnets'));
});

it('subnet options write goes to the subnet id path', async () => {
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

it('a queued subnet create with this id: the page says it exists only in the batch', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'POST' && path === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/subnets/${SN}`) return Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } });
		return new Response(null, { status: 500 });
	});
	queue({ method: 'POST', path: '/v1/subnets', body: { id: SN, network: '10.5.0.0/24' }, form: '/subnets/new' });
	render(Entity);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: '10.5.0.0/24' })).toBeInTheDocument();
	expect(screen.queryByText('not found')).not.toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
	expect(screen.getByRole('link', { name: '+ Pool' })).toHaveAttribute('href', `/pools/new?subnet=${SN}`);
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'group:g1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[1]).toEqual({ method: 'PATCH', path: SP, body: { parent: 'group:g1' }, form: `/subnets/${SN}` });
});

const LS = 'lease=01a2421f-1f6d-7173-ac8f-e711a9bf8777';
const lease = { id: LS, address: '10.5.0.50', client_key: 'hw:1:aa:bb:cc:00:00:09', hardware: 'aa:bb:cc:00:00:09', client_hostname: 'laptop-7', subnet_id: SN, starts: '2026-12-05T08:00:00Z', ends: null, first_seen: '2026-12-01T08:00:00Z', last_seen: '2026-12-05T08:00:00Z', statements: [] };
const gridBody = { subnet: { id: SN, network: '10.5.0.0', prefix: 24 }, revision: 'draft', as_of: '2026-12-05T10:00:00Z', ranges: { static: null, reservation: null }, cells: [{ address: '10.5.0.50', state: 'leased', flags: [], lease: { id: LS, client: 'laptop-7', hostname: 'laptop-7', ends: null } }] };
const mockLeases = () =>
	mock((c) => {
		if (c.path === '/v1/leases') return Response.json({ as_of: '2026-12-05T10:00:00Z', sync: null, dhcpd: { running: true, started_at: 'x', ready: true }, leases: [lease], findings: [{ code: 'L-abandoned', message: 'address 10.5.0.77 is abandoned', address: '10.5.0.77' }] });
		if (c.path === '/v1/leases/history') return Response.json({ leases: [{ ...lease, id: 'lease=01a2421f-1f6d-7173-ac8f-e711a9bf8778', address: '10.5.0.60', client_hostname: 'old-phone', ended_at: '2026-12-04T09:00:00Z', end_state: 'expired' }] });
		if (c.path === `${SP}/grid`) return Response.json(gridBody);
		return undefined;
	});

it('subnet page lists the active leases, the findings, and the collapsed history', async () => {
	mockLeases();
	render(Entity);
	const row = (await screen.findByText('laptop-7', { selector: 'td' })).closest('tr')!;
	expect(row).toHaveTextContent('10.5.0.50');
	expect(row).toHaveTextContent('aa:bb:cc:00:00:09');
	expect(row).toHaveTextContent('never');
	expect(await screen.findByText(/L-abandoned/)).toBeInTheDocument();
	const history = screen.getByText(/History \(1\)/).closest('details')!;
	expect(history).not.toHaveAttribute('open');
	expect(history).toHaveTextContent('old-phone');
	expect(history).toHaveTextContent('expired');
});

it('clicking a leased grid cell selects its lease row', async () => {
	mockLeases();
	const { container } = render(Entity);
	await screen.findByText('laptop-7', { selector: 'td' });
	await fireEvent.click(await vi.waitFor(() => { const b = container.querySelector('button.cell'); expect(b).not.toBeNull(); return b as HTMLElement; }));
	expect(container.querySelector('tr.selected')).toHaveTextContent('laptop-7');
});
