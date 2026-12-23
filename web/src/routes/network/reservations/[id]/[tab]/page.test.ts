import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import { goto } from '$app/navigation';
const ID = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
import Page from './+page.svelte';

const nas = {
	id: ID,
	name: 'nas-01',
	mac: 'aa:bb:cc:00:00:01',
	hardware: { type: 'ethernet', address: 'aa:bb:cc:00:00:01' },
	fixed_addresses: ['192.0.2.21'],
	options: [{ name: 'routers', op: 'option', value: '192.0.2.1' }],
	statements: [{ keyword: 'ddns-hostname', text: 'ddns-hostname "nas";' }],
	parent: 'global',
	other: []
};
const lease = { id: 'lease=1', address: '192.0.2.21', client_key: 'hw:ethernet:aa', client_hostname: 'nas-01', subnet_id: '', starts: '2026-12-01T10:00:00Z', ends: '2026-12-02T10:00:00Z', statements: [] };
const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8001';
let subnetStatus = 200;
let urls: URL[] = [];
beforeEach(() => {
	urls = [];
	subnetStatus = 200;
	vi.mocked(goto).mockClear();
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		const path = decodeURIComponent(u.pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/reservations/${ID}`) return Response.json(nas, { headers: { ETag: '"d1"' } });
		if (path === `/v1/subnets/${SN}`) return subnetStatus === 200 ? Response.json({ id: SN, network: '192.0.2.0/24' }) : new Response(null, { status: subnetStatus });
		if (path === '/v1/leases') return Response.json({ leases: [lease], page: { total: 1, offset: 0, limit: 25 } });
		if (path === '/v1/dns/findings')
			return Response.json({
				items: [{ id: 'f1', zone: 'z', name: 'nas-01.z', type: 'A', value: '192.0.2.21', kind: 'unattributed', detail: '', host_id: ID, first_seen: '2026-12-01T10:00:00Z', last_seen: '2026-12-01T10:00:00Z', resolved_at: null, removable: false }],
				next: '',
				page: { total: 1, next: '' }
			});
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string, query = '') => {
	st.page.params = { id: ID, tab };
	st.page.url = new URL(`http://x/network/reservations/${ID}/${tab}${query}`);
};
const crumbs = () => [...document.querySelectorAll('nav.crumb a')].map((a) => [a.textContent, a.getAttribute('href')]);

it('tab=leases requests the leases of the host and shows the rows', async () => {
	at('leases');
	render(Page);
	expect(await screen.findByText('192.0.2.21')).toBeInTheDocument();
	const req = urls.find((u) => u.pathname === '/v1/leases')!;
	expect(req.searchParams.get('host')).toBe(ID);
});

it('tab=dns requests the findings of the host and shows the count', async () => {
	at('dns');
	render(Page);
	expect(await screen.findByText('nas-01.z')).toBeInTheDocument();
	expect(screen.getByText('1 findings')).toBeInTheDocument();
	const req = urls.find((u) => u.pathname === '/v1/dns/findings')!;
	expect(req.searchParams.get('host')).toBe(ID);
	expect(req.searchParams.get('open')).toBe('false');
});

it('tab=options shows the options editor, the form is hidden', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
	expect(screen.getByLabelText('Fixed addresses')).not.toBeVisible();
});

it('the tab links point at the tabbed routes and carry counts', async () => {
	at('general');
	render(Page);
	const nav = await screen.findByRole('navigation', { name: 'Sections' });
	expect(await screen.findByLabelText('Fixed addresses')).toBeVisible();
	expect(nav.querySelector('a[href="/network/reservations/' + ID + '/blocks"]')).not.toBeNull();
	expect(screen.queryByRole('button', { name: 'Edit routers' })).toBeNull();
});

it('Delete… on the Leases tab opens the dialog', async () => {
	at('leases');
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	expect(await screen.findByText('Delete reservation nas-01?')).toBeVisible();
});

it('opened from the overall list, the crumb leads back to it', async () => {
	at('general');
	render(Page);
	await screen.findByLabelText('Fixed addresses');
	expect(crumbs()).toEqual([['Reservations', '/network/reservations']]);
});

it('opened from a subnet, the crumb leads back to the reservations of that subnet', async () => {
	at('general', `?from=${SN}`);
	render(Page);
	await screen.findByRole('link', { name: '192.0.2.0/24' });
	expect(crumbs()).toEqual([
		['Subnets', '/network/subnets'],
		['192.0.2.0/24', `/network/subnets/${SN}/general`],
		['Reservations', `/network/subnets/${SN}/reservations`]
	]);
});

it('opened from a subnet, the tabs keep it and the open one stays marked', async () => {
	at('leases', `?from=${SN}`);
	render(Page);
	const nav = await screen.findByRole('navigation', { name: 'Sections' });
	expect([...nav.querySelectorAll('a')].every((a) => a.getAttribute('href')?.endsWith(`?from=${SN}`))).toBe(true);
	expect(nav.querySelector('[aria-current="page"]')).toHaveTextContent('Leases');
});

it('a subnet that is gone, or a malformed one, falls back to the overall list', async () => {
	subnetStatus = 404;
	at('general', `?from=${SN}`);
	const { unmount } = render(Page);
	await waitFor(() => expect(crumbs()).toEqual([['Reservations', '/network/reservations']]));
	unmount();
	at('general', '?from=//example.com');
	render(Page);
	await screen.findByLabelText('Fixed addresses');
	expect(crumbs()).toEqual([['Reservations', '/network/reservations']]);
});

it.each([
	['', '/network/reservations'],
	[`?from=${SN}`, `/network/subnets/${SN}/reservations`]
])('after a delete with %j the list it was opened from opens', async (query, target) => {
	at('general', query);
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
	await waitFor(() => expect(goto).toHaveBeenCalledWith(target));
});
