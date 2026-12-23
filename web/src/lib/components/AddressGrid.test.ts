import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import AddressGrid from './AddressGrid.svelte';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8001';
const HOST = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
const LEASE = 'lease=01a2421f-1f6d-7173-ac8f-e711a9bf8777';

type Cell = Record<string, unknown>;
function cells(over: Record<string, Cell> = {}): Cell[] {
	return Array.from({ length: 256 }, (_, i) => {
		const address = `192.168.30.${i}`;
		const base: Cell = { address, state: i === 0 ? 'network' : i === 255 ? 'broadcast' : 'unassigned', flags: [] };
		return { ...base, ...(over[address] ?? {}) };
	});
}
const grid = (over: Record<string, Cell> = {}, as_of: string | null = '2026-12-05T10:00:00Z') => ({
	subnet: { id: SN, network: '192.168.30.0', prefix: 24 },
	revision: 'draft',
	as_of,
	ranges: { static: null, reservation: null },
	cells: cells(over)
});
const fixtures = {
	'192.168.30.30': { state: 'unassigned', flags: ['clickable', 'reservation-range'] },
	'192.168.30.40': { state: 'pool-free', flags: [], pool_id: 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8002' },
	'192.168.30.50': { state: 'reserved', flags: ['pending'], host: { id: HOST, name: 'nas-01' } },
	'192.168.30.60': { state: 'leased', flags: ['clash'], lease: { id: LEASE, client: 'laptop', hostname: 'laptop', ends: null } }
};
function mock(handler: (path: string, method: string, search: string) => Response | undefined) {
	const calls: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push(`${req.method} ${u.pathname}${u.search}`);
		return handler(u.pathname, req.method, u.search) ?? new Response(null, { status: 500 });
	});
	return calls;
}
afterEach(() => vi.unstubAllGlobals());
const ok = (g = grid(fixtures)) => mock((p) => (p.endsWith('/grid') ? Response.json(g) : undefined));

it('draws 256 cells for a /24 with row labels, last octets and a legend', async () => {
	ok();
	const { container } = render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await vi.waitFor(() => expect(container.querySelectorAll('.cell').length).toBe(256));
	expect(screen.getByText('.0')).toBeInTheDocument();
	expect(screen.getByText('.16')).toBeInTheDocument();
	expect(screen.getByText('.240')).toBeInTheDocument();
	expect(container.querySelector('.cell[title^="192.168.30.30"]')).toHaveTextContent('30');
	expect(screen.getByRole('list', { name: 'Legend' })).toBeInTheDocument();
	expect(container.querySelector('.cell[title^="192.168.30.40"]')).toHaveClass('state-pool-free');
	expect(container.querySelector('.cell[title^="192.168.30.0"]')).toHaveClass('state-network');
	expect(container.querySelector('.cell[title^="192.168.30.50"]')).toHaveClass('pending');
	expect(container.querySelector('.cell[title^="192.168.30.60"]')).toHaveClass('clash');
	expect(screen.getByText(/leases as of/)).toBeInTheDocument();
});

it('says "no leases read yet" without as_of', async () => {
	ok(grid(fixtures, null));
	render(AddressGrid, { subnetId: SN, revision: 'draft' });
	expect(await screen.findByText('no leases read yet')).toBeInTheDocument();
});

it('a clickable cell links to the new reservation with the address and the subnet', async () => {
	ok();
	const { container } = render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await vi.waitFor(() => expect(container.querySelectorAll('.cell').length).toBe(256));
	const a = container.querySelector('.cell[title^="192.168.30.30"]') as HTMLElement;
	expect(a.tagName).toBe('A');
	expect(a).toHaveAttribute('href', `/network/reservations/new?address=192.168.30.30&parent=${SN}`);
});

it('a pool-free cell and a plain unassigned cell are neither link nor button', async () => {
	ok();
	const { container } = render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await vi.waitFor(() => expect(container.querySelectorAll('.cell').length).toBe(256));
	for (const ip of ['192.168.30.40', '192.168.30.31']) {
		const c = container.querySelector(`.cell[title^="${ip}"]`) as HTMLElement;
		expect(['A', 'BUTTON']).not.toContain(c.tagName);
	}
});

it('a reserved cell links to its host; a leased cell selects its lease', async () => {
	ok();
	const onselectlease = vi.fn();
	const { container } = render(AddressGrid, { subnetId: SN, revision: 'draft', onselectlease });
	await vi.waitFor(() => expect(container.querySelectorAll('.cell').length).toBe(256));
	expect(container.querySelector('.cell[title^="192.168.30.50"]')).toHaveAttribute('href', `/network/reservations/${HOST}/general?from=${SN}`);
	await fireEvent.click(container.querySelector('.cell[title^="192.168.30.60"]') as HTMLElement);
	expect(onselectlease).toHaveBeenCalledWith(LEASE);
});

it('a subnet too large shows its usage', async () => {
	mock(() => Response.json({ title: 'x', errors: [{ code: 'grid_too_large', message: 'grids are drawn for /22 and smaller subnets' }] }, { status: 422 }));
	render(AddressGrid, { subnetId: SN, revision: 'draft', usage: { size: 65536, pool: 20, reserved: 2, leased: 3 } });
	expect(await screen.findByText('grids are drawn for /22 and smaller subnets.')).toBeInTheDocument();
	expect(screen.getByText('3 leased · 2 reserved · 20 in pools · 65536 addresses')).toBeInTheDocument();
});

it('another 422 is shown as a problem', async () => {
	mock(() => Response.json({ title: 'invalid', errors: [{ code: 'bad_thing', message: 'something else is wrong' }] }, { status: 422 }));
	const { container } = render(AddressGrid, { subnetId: SN, revision: 'draft', usage: { size: 1, pool: 0, reserved: 0, leased: 0 } });
	expect(await screen.findByText(/something else is wrong/)).toBeInTheDocument();
	expect(container.querySelector('p[role="status"]')).toBeNull();
	expect(screen.queryByText(/addresses$/)).toBeNull();
});

it('a grid read without an answer says so', async () => {
	vi.stubGlobal('fetch', () => Promise.reject(new TypeError('offline')));
	render(AddressGrid, { subnetId: SN, revision: 'draft' });
	expect(await screen.findByText(/check the connection and reload/)).toBeInTheDocument();
});

it('the deployed toggle asks for the deployed revision', async () => {
	const calls = ok();
	render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await screen.findByText(/leases as of/);
	await fireEvent.click(screen.getByLabelText('Deployed'));
	await vi.waitFor(() => expect(calls.some((c) => c.includes('revision=deployed'))).toBe(true));
});

const readNow = (answer: Response) =>
	mock((p, m) => (p.endsWith('/grid') ? Response.json(grid(fixtures)) : p === '/v1/leases/sync' && m === 'POST' ? answer : undefined));

it('Read leases now shows the stored answer and tells the page', async () => {
	readNow(Response.json({ stored: true, preview: false, dhcpd: { running: true, ready: true }, read_at: 'x', counts: { added: 2, ended: 1 }, leases: 9 }));
	const onsynced = vi.fn();
	render(AddressGrid, { subnetId: SN, revision: 'draft', onsynced });
	await fireEvent.click(await screen.findByRole('button', { name: 'Read leases now' }));
	expect(await screen.findByText('stored: 9 leases (added 2, ended 1)')).toBeInTheDocument();
	await vi.waitFor(() => expect(onsynced).toHaveBeenCalled());
});

it('Read leases now shows the preview answer', async () => {
	readNow(Response.json({ stored: false, preview: true, dhcpd: { running: false, ready: false }, read_at: 'x', leases: 3 }));
	render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await fireEvent.click(await screen.findByRole('button', { name: 'Read leases now' }));
	expect(await screen.findByText('dhcpd is stopped: preview only, not stored')).toBeInTheDocument();
});

it('Read leases now without an answer shows it and is enabled again', async () => {
	mock((p, m) => {
		if (p.endsWith('/grid')) return Response.json(grid(fixtures));
		if (p === '/v1/leases/sync' && m === 'POST') throw new TypeError('Failed to fetch');
	});
	render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await fireEvent.click(await screen.findByRole('button', { name: 'Read leases now' }));
	expect(await screen.findByText(/may or may not have been saved/)).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Read leases now' })).toBeEnabled();
});

it('Read leases now shows the 503 problem', async () => {
	readNow(Response.json({ title: 'leases_unavailable', detail: 'the leases service did not answer', last_sync: null }, { status: 503 }));
	render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await fireEvent.click(await screen.findByRole('button', { name: 'Read leases now' }));
	expect(await screen.findByText('leases_unavailable')).toBeInTheDocument();
});

it('ignores a slower answer for the revision no longer asked for', async () => {
	let releaseDraft!: () => void;
	const draftGate = new Promise<void>((r) => (releaseDraft = r));
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.search.includes('revision=draft')) {
			await draftGate;
			return Response.json(grid(fixtures));
		}
		return Response.json({ ...grid({}), revision: 'deployed' });
	});
	const { container } = render(AddressGrid, { subnetId: SN, revision: 'draft' });
	await fireEvent.click(screen.getByLabelText('Deployed'));
	await vi.waitFor(() => expect(container.querySelectorAll('.cell').length).toBe(256));
	expect(container.querySelector('.cell[title^="192.168.30.50"]')).toHaveClass('state-unassigned');
	releaseDraft(); // the draft answer arrives last
	await new Promise((r) => setTimeout(r, 50));
	expect(container.querySelector('.cell[title^="192.168.30.50"]')).toHaveClass('state-unassigned');
	expect(container.querySelector('.cell[title^="192.168.30.50"]')).not.toHaveClass('state-reserved');
});
