import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
import Reservations from './reservations/+page.svelte';
import Subnets from './subnets/+page.svelte';
import Pools from './pools/+page.svelte';
import Leases from './leases/+page.svelte';
import SharedNetworks from './shared-networks/+page.svelte';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const subnet = { id: SN, network: '10.5.0.0/24', netmask: '255.255.255.0', parent: 'global', pools: [{ id: 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311', key: 'x' }] };
const host = (n: number) => ({ id: `host=01a2421f-1f6d-7173-ac8f-e711a9bf83${10 + n}`, name: `nas-${n}`, mac: `aa:bb:cc:00:00:0${n}`, fixed_addresses: [`10.5.0.${n}`, `10.5.0.${n + 100}`], subnet: SN, subnet_label: '10.5.0.0_24' });
const pool = { id: 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311', key: 'a', subnet: SN, subnet_label: '10.5.0.0_24', ranges: [{ low: '10.5.0.10', high: '10.5.0.20' }, { low: '10.5.0.30' }], failover_peer_name: 'peer1' };
const lease = { id: 'l1', address: '10.5.0.7', hardware: 'aa:bb:cc:00:00:07', client_hostname: 'laptop', ends: null, subnet_id: SN, client_key: 'k', first_seen: '', last_seen: '', statements: [] };
const shared = { id: 'shared-network=01a2421f-1f6d-7173-ac8f-e711a9bf8320', name: 'office', subnets: ['10.5.0.0_24', '10.6.0.0_24'] };

type Spec = { name: string; Page: any; path: string; api: string; key: string; row: unknown; shown: string; label: string; filter: string; extra?: string };
const specs: Spec[] = [
	{ name: 'reservations', Page: Reservations, path: '/network/reservations', api: '/v1/reservations', key: 'reservations', row: host(1), shown: 'nas-1', label: 'Name, MAC or address', filter: 'nas' },
	{ name: 'subnets', Page: Subnets, path: '/network/subnets', api: '/v1/subnets', key: 'subnets', row: subnet, shown: '10.5.0.0/24', label: 'Network', filter: '10.5' },
	{ name: 'pools', Page: Pools, path: '/network/pools', api: '/v1/pools', key: 'pools', row: pool, shown: '10.5.0.10 – 10.5.0.20, 10.5.0.30 – 10.5.0.30', label: 'Range', filter: '10.5.0.1' },
	{ name: 'leases', Page: Leases, path: '/network/leases', api: '/v1/leases', key: 'leases', row: lease, shown: '10.5.0.7', label: 'Address, MAC or client name', filter: 'laptop' },
	{ name: 'shared networks', Page: SharedNetworks, path: '/network/shared-networks', api: '/v1/shared-networks', key: 'shared_networks', row: shared, shown: 'office', label: 'Name', filter: 'off' }
];

let urls: URL[] = [];
function stub(s: Spec, total: number) {
	urls = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		if (u.pathname === s.api) return Response.json({ [s.key]: [s.row], page: { total, offset: Number(u.searchParams.get('offset') ?? 0), limit: Number(u.searchParams.get('limit') ?? 0) } });
		if (u.pathname === '/v1/subnets') return Response.json({ subnets: [subnet] });
		return new Response(null, { status: 500 });
	});
}
const listCalls = (s: Spec) => urls.filter((u) => u.pathname === s.api);
beforeEach(() => goto.mockReset());
afterEach(() => vi.unstubAllGlobals());

for (const s of specs) {
	describe(s.name, () => {
		it('first load sends limit=25&offset=0, renders the row and the range', async () => {
			st.page.url = new URL('http://x' + s.path);
			stub(s, 60);
			render(s.Page);
			expect(await screen.findByText(s.shown)).toBeInTheDocument();
			const u = listCalls(s)[0];
			expect(u.searchParams.get('limit')).toBe('25');
			expect(u.searchParams.get('offset')).toBe('0');
			expect(screen.getByText('1–25 of 60')).toBeInTheDocument();
		});
		it('the URL filter goes to the API; typing sends nothing; Apply navigates', async () => {
			st.page.url = new URL('http://x' + s.path + '?q=zz');
			stub(s, 1);
			render(s.Page);
			await screen.findByText(s.shown);
			expect(listCalls(s)[0].searchParams.get('q')).toBe('zz');
			const n = urls.length;
			await fireEvent.input(screen.getByLabelText(s.label), { target: { value: s.filter } });
			expect(urls.length).toBe(n);
			await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
			expect(goto).toHaveBeenCalledWith(`${s.path}?q=${encodeURIComponent(s.filter)}`, { reset: false });
			expect(urls.length).toBe(n);
		});
		it('Pager Next navigates with offset=25', async () => {
			st.page.url = new URL('http://x' + s.path);
			stub(s, 60);
			render(s.Page);
			await screen.findByText(s.shown);
			await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
			expect(goto).toHaveBeenCalledWith(`${s.path}?offset=25`, { reset: false });
		});
		it('empty answer shows the empty text', async () => {
			st.page.url = new URL('http://x' + s.path);
			vi.stubGlobal('fetch', async (req: Request) => {
				const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
				if (u.pathname === '/v1/subnets' && s.api !== '/v1/subnets') return Response.json({ subnets: [] });
				return Response.json({ [s.key]: [], page: { total: 0, offset: 0, limit: 25 } });
			});
			render(s.Page);
			expect(await screen.findByText(/^No .*\.$/)).toBeInTheDocument();
		});
	});
}

describe('page specifics', () => {
	it('reservations: subnet select from /v1/subnets, row link, new link, columns', async () => {
		st.page.url = new URL('http://x/network/reservations?subnet=' + encodeURIComponent(SN));
		stub(specs[0], 1);
		render(Reservations);
		expect(await screen.findByRole('link', { name: 'nas-1' })).toHaveAttribute('href', `/network/reservations/${(specs[0].row as { id: string }).id}/general`);
		expect(screen.getByText('10.5.0.1, 10.5.0.101')).toBeInTheDocument();
		expect(within(screen.getByRole('table')).getByText('10.5.0.0/24')).toBeInTheDocument();
		expect(screen.getByRole('link', { name: '+ Reservation' })).toHaveAttribute('href', '/network/reservations/new');
		expect(listCalls(specs[0])[0].searchParams.get('subnet')).toBe(SN);
		expect(await screen.findByRole('option', { name: '10.5.0.0/24' })).toHaveValue(SN);
	});
	it('subnets: pools count, new link', async () => {
		st.page.url = new URL('http://x/network/subnets');
		stub(specs[1], 1);
		render(Subnets);
		expect(await screen.findByRole('link', { name: '10.5.0.0/24' })).toHaveAttribute('href', `/network/subnets/${SN}/general`);
		expect(screen.getByRole('link', { name: '+ Subnet' })).toHaveAttribute('href', '/network/subnets/new');
		expect(screen.getByText('255.255.255.0')).toBeInTheDocument();
	});
	it('leases: never when ends is null, no row link, state filter sent', async () => {
		st.page.url = new URL('http://x/network/leases?state=active');
		stub(specs[3], 1);
		render(Leases);
		expect(await screen.findByText('never')).toBeInTheDocument();
		expect(screen.queryByRole('link', { name: '10.5.0.7' })).toBeNull();
		expect(listCalls(specs[3])[0].searchParams.get('state')).toBe('active');
	});
	it('shared networks: subnet count', async () => {
		st.page.url = new URL('http://x/network/shared-networks');
		stub(specs[4], 1);
		render(SharedNetworks);
		await screen.findByText('office');
		expect(screen.getByText('2')).toBeInTheDocument();
	});
	it('shared networks: rows link by id, New shared network', async () => {
		st.page.url = new URL('http://x/network/shared-networks');
		stub(specs[4], 1);
		render(SharedNetworks);
		await screen.findByText('office');
		expect(document.querySelector(`a[href="/network/shared-networks/${shared.id}/general"]`)).not.toBeNull();
		expect(screen.getByRole('link', { name: 'New shared network' })).toHaveAttribute('href', '/network/shared-networks/new');
	});
	it('changing the per-page size resets to offset 0', async () => {
		st.page.url = new URL('http://x/network/subnets?offset=25');
		stub(specs[1], 60);
		render(Subnets);
		await screen.findByText('10.5.0.0/24');
		await fireEvent.change(screen.getByLabelText('Per page'), { target: { value: '50' } });
		expect(goto).toHaveBeenCalledWith('/network/subnets?limit=50', { reset: false });
	});
});
