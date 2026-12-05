import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/reservations/new') } }));
vi.mock('$app/state', () => st);
import New from './+page.svelte';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8001';
const cell = (address: string, flags: string[]) => ({ address, state: 'unassigned', flags });
function mock() {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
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
	st.page.url = new URL('http://x/reservations/new');
});

it('?address=&parent= fills the fixed-addresses input and the parent', async () => {
	mock();
	st.page.url = new URL(`http://x/reservations/new?address=192.168.30.30&parent=${SN}`);
	render(New);
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.30');
	expect(screen.getByLabelText('Parent')).toHaveValue(SN);
	expect(screen.getByRole('button', { name: 'Create in draft' })).toBeInTheDocument();
	await new Promise((r) => setTimeout(r, 30));
	expect(screen.queryByText('outside the reservation range')).toBeNull();
});

it('a static-range address shows the warning', async () => {
	mock();
	st.page.url = new URL(`http://x/reservations/new?address=192.168.30.10&parent=${SN}`);
	render(New);
	expect(await screen.findByText('outside the reservation range')).toBeInTheDocument();
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('192.168.30.10');
});

it('without the query the form is empty', () => {
	mock();
	render(New);
	expect(screen.getByLabelText('Fixed addresses')).toHaveValue('');
});
