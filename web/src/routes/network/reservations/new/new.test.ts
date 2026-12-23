import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import { goto } from '$app/navigation';
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/network/reservations/new') } }));
vi.mock('$app/state', () => st);
import New from './+page.svelte';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8001';
const cell = (address: string, flags: string[]) => ({ address, state: 'unassigned', flags });
function mock() {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/ids') return Response.json({ id: 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8297' });
		if (decodeURIComponent(u.pathname) === `/v1/subnets/${SN}/grid`)
			return Response.json({
				subnet: { id: SN, network: '192.168.30.0', prefix: 24 },
				revision: 'draft',
				as_of: null,
				ranges: { static: '192.168.30.1-192.168.30.29', reservation: '192.168.30.30-192.168.30.99' },
				cells: [cell('192.168.30.10', ['static-range', 'clickable']), cell('192.168.30.30', ['reservation-range', 'clickable'])]
			});
		return new Response(null, { status: 500 });
	});
}
afterEach(() => {
	vi.unstubAllGlobals();
	st.page.url = new URL('http://x/network/reservations/new');
});

it('?address=&parent= fills the fixed-addresses input and the parent', async () => {
	mock();
	st.page.url = new URL(`http://x/network/reservations/new?address=192.168.30.30&parent=${SN}`);
	render(New);
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.30');
	expect(screen.getByLabelText('Parent')).toHaveValue(SN);
	expect(screen.getByRole('button', { name: 'Create in draft' })).toBeInTheDocument();
	await new Promise((r) => setTimeout(r, 30));
	expect(screen.queryByText('outside the reservation range')).toBeNull();
});

it('a static-range address shows the warning', async () => {
	mock();
	st.page.url = new URL(`http://x/network/reservations/new?address=192.168.30.10&parent=${SN}`);
	render(New);
	expect(await screen.findByText('outside the reservation range')).toBeInTheDocument();
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.10');
});

it('without the query the form is empty', () => {
	mock();
	render(New);
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('');
});

const LS = 'lease=01a2421f-1f6d-7173-ac8f-e711a9bf9001';
const free = (a: string) => cell(a, ['reservation-range', 'clickable']);
function mockLease(lease: Record<string, unknown>, cells: unknown[], reservation: string | null = '192.168.30.30-192.168.30.99') {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const p = decodeURIComponent(u.pathname);
		if (p === '/v1/ids') return Response.json({ id: 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8297' });
		if (p === `/v1/leases/${LS}`) return Response.json({ id: LS, subnet_id: SN, address: '192.168.30.150', uid: '01:02', client_hostname: '', hardware: '', history: false, ...lease });
		if (p === `/v1/subnets/${SN}/grid`)
			return Response.json({ subnet: { id: SN, network: '192.168.30.0', prefix: 24 }, revision: 'draft', as_of: null, ranges: { static: null, reservation }, cells });
		return new Response(null, { status: 500 });
	});
	st.page.url = new URL(`http://x/network/reservations/new?parent=${SN}&lease=${LS}`);
}
const gridCells = [
	{ address: '192.168.30.20', state: 'reserved', flags: ['reservation-range', 'clickable'] },
	free('192.168.30.21'),
	free('192.168.30.22'),
	cell('192.168.30.150', ['pool', 'clickable'])
];

it('?lease= fills MAC and name and offers the free reservation-range addresses', async () => {
	mockLease({ hardware: 'ethernet 02:00:00:00:00:61', client_hostname: 'pc-a' }, gridCells);
	render(New);
	const picker = await screen.findByLabelText('Address from the reservation range');
	expect([...picker.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['192.168.30.21', '192.168.30.22']);
	expect(document.body.textContent).toMatch(/From lease\s*192\.168\.30\.150.*02:00:00:00:00:61.*uid\s*01:02/);
	expect(screen.getByLabelText('MAC address')).toHaveValue('02:00:00:00:00:61');
	expect(screen.getByLabelText('Name')).toHaveValue('pc-a');
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.21');
	await fireEvent.change(picker, { target: { value: '192.168.30.22' } });
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.22');
	expect(screen.getByLabelText('Name')).toHaveValue('pc-a');
});

it('?lease= without a hostname leaves the name empty', async () => {
	mockLease({ hardware: 'ethernet 02:00:00:00:00:61' }, gridCells);
	render(New);
	await screen.findByLabelText('Address from the reservation range');
	expect(screen.getByLabelText('Name')).toHaveValue('');
});

it('?lease= with no free cell shows the message and an empty fixed address', async () => {
	mockLease({ hardware: 'ethernet 02:00:00:00:00:61' }, [gridCells[0], gridCells[3]]);
	render(New);
	expect(await screen.findByText('No free address in the reservation range')).toBeInTheDocument();
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('');
});

it('?lease= with no reservation range offers every clickable cell', async () => {
	mockLease({ hardware: 'ethernet 02:00:00:00:00:61' }, gridCells, null);
	render(New);
	const picker = await screen.findByLabelText('Address from the reservation range');
	expect(picker.querySelectorAll('option').length).toBe(4);
});

it('?lease= reports a failed lease fetch', async () => {
	mockLease({}, gridCells);
	const ok = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) =>
		decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname) === `/v1/leases/${LS}`
			? Response.json({ title: 'Not Found', detail: 'no such lease' }, { status: 404, headers: { 'content-type': 'application/problem+json' } })
			: ok(req)
	);
	render(New);
	const a = await screen.findByRole('alert');
	expect(a.textContent).toContain("Could not load the lease or the subnet's addresses: no such lease");
});

it('?lease= without parent reports a malformed link', async () => {
	mock();
	st.page.url = new URL(`http://x/network/reservations/new?lease=${LS}`);
	render(New);
	expect((await screen.findByRole('alert')).textContent).toContain('missing or malformed link');
});

it('?lease= picking another address keeps every typed field', async () => {
	mockLease({ hardware: 'ethernet 02:00:00:00:00:61', client_hostname: 'pc-a' }, gridCells);
	render(New);
	const picker = await screen.findByLabelText('Address from the reservation range');
	await fireEvent.input(screen.getByLabelText('Client ID'), { target: { value: 'myphone' } });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'pc-b' } });
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'global' } });
	await fireEvent.change(picker, { target: { value: '192.168.30.22' } });
	expect(screen.getByLabelText('Client ID')).toHaveValue('myphone');
	expect(screen.getByLabelText('Name')).toHaveValue('pc-b');
	expect(screen.getByLabelText('Parent')).toHaveValue('global');
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.22');
});

it('?lease= a pick keeps the hardware kind', async () => {
	mockLease({ hardware: 'ethernet 02:00:00:00:00:61' }, gridCells);
	render(New);
	const picker = await screen.findByLabelText('Address from the reservation range');
	await fireEvent.click(screen.getByRole('radio', { name: 'Other hardware' }));
	await fireEvent.change(picker, { target: { value: '192.168.30.22' } });
	expect(screen.getByRole('radio', { name: 'Other hardware' })).toBeChecked();
});

it('?lease= picking back the first address sets it again', async () => {
	mockLease({ hardware: 'ethernet 02:00:00:00:00:61' }, gridCells);
	render(New);
	const picker = await screen.findByLabelText('Address from the reservation range');
	await fireEvent.change(picker, { target: { value: '192.168.30.22' } });
	await fireEvent.change(picker, { target: { value: '192.168.30.21' } });
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.21');
});

it.each([
	['', '/network/reservations', ''],
	[`?parent=${SN}`, `/network/subnets/${SN}/reservations`, `?from=${SN}`]
])('opened with %j, the crumb and the page after creating keep where it started', async (query, list, kept) => {
	const H = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8297';
	vi.mocked(goto).mockClear();
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (p === '/v1/ids') return Response.json({ id: H });
		if (p === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (p === `/v1/subnets/${SN}`) return Response.json({ id: SN, network: '192.168.30.0/24' });
		if (p === '/v1/reservations' && req.method === 'POST') return Response.json({ id: H }, { status: 201 });
		return new Response(null, { status: 500 });
	});
	st.page.url = new URL(`http://x/network/reservations/new${query}`);
	render(New);
	expect(screen.getByRole('link', { name: 'Reservations' })).toHaveAttribute('href', list);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'pc-a' } });
	await fireEvent.input(screen.getByLabelText('MAC address'), { target: { value: '02:00:00:00:00:61' } });
	await waitFor(() => expect(screen.getByRole('button', { name: 'Create in draft' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await waitFor(() => expect(goto).toHaveBeenCalledWith(`/network/reservations/${H}/general${kept}`));
});
