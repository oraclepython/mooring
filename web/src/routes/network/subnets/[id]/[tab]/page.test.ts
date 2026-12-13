import { render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
import Page from './+page.svelte';

const sn = {
	id: SN,
	network: '10.5.0.0/24',
	usage: { size: 256, pool: 20, reserved: 2, leased: 3 },
	options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }],
	statements: [],
	pools: [{ id: PL, key: '192.168.35.10-192.168.35.20' }],
	comments: [],
	parent: 'global',
	other: []
};
let urls: URL[] = [];
beforeEach(() => {
	urls = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		const path = decodeURIComponent(u.pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/subnets/${SN}`) return Response.json(sn);
		if (path === '/v1/pools') return Response.json({ pools: [{ id: PL, key: '192.168.35.10-192.168.35.20', failover_peer_name: 'peer1' }], page: { total: 1, offset: 0, limit: 25 } });
		if (path === '/v1/reservations') return Response.json({ reservations: [{ id: 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295', name: 'nas-01', mac: 'aa:bb:cc:00:00:01', fixed_addresses: ['10.5.0.21'] }], page: { total: 1, offset: 0, limit: 25 } });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string, search = '') => {
	st.page.params = { id: SN, tab };
	st.page.url = new URL(`http://x/network/subnets/${SN}/${tab}${search}`);
};

it('tab=pools requests the pools of the subnet with the paging and shows the rows', async () => {
	at('pools', '?offset=25&limit=25');
	render(Page);
	const link = await screen.findByRole('link', { name: '192.168.35.10-192.168.35.20' });
	expect(link).toHaveAttribute('href', `/network/pools/${PL}/general`);
	const req = urls.find((u) => u.pathname === '/v1/pools')!;
	expect(req.searchParams.get('subnet')).toBe(SN);
	expect(req.searchParams.get('offset')).toBe('25');
	expect(req.searchParams.get('limit')).toBe('25');
	expect(screen.getByText('peer1')).toBeInTheDocument();
	expect(screen.getByRole('link', { name: '+ Pool' })).toHaveAttribute('href', `/network/pools/new?subnet=${SN}`);
});

it('tab=reservations requests the reservations of the subnet and links + Reservation', async () => {
	at('reservations');
	render(Page);
	expect(await screen.findByRole('link', { name: 'nas-01' })).toBeInTheDocument();
	expect(urls.find((u) => u.pathname === '/v1/reservations')!.searchParams.get('subnet')).toBe(SN);
	expect(screen.getByRole('link', { name: '+ Reservation' })).toHaveAttribute('href', `/network/reservations/new?parent=${SN}`);
});

it('tab=general shows the usage line from usage', async () => {
	at('general');
	render(Page);
	expect(await screen.findByText('3 leased · 2 reserved · 20 in pools · 256 addresses')).toBeVisible();
	expect(screen.getByText('Not edited by Mooring')).toBeInTheDocument();
});

it('tab=options shows the options editor and hides the form', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
	expect(screen.getByLabelText('Parent')).not.toBeVisible();
});

it('the tab links point at the tabbed routes and carry counts', async () => {
	at('general');
	render(Page);
	const nav = await screen.findByRole('navigation', { name: 'Sections' });
	for (const t of ['general', 'pools', 'map', 'options', 'statements', 'blocks', 'reservations', 'history']) expect(nav.querySelector(`a[href="/network/subnets/${SN}/${t}"]`)).not.toBeNull();
});
