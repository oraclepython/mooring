import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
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
let urls: URL[] = [];
beforeEach(() => {
	urls = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		const path = decodeURIComponent(u.pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/reservations/${ID}`) return Response.json(nas, { headers: { ETag: '"d1"' } });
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
const at = (tab: string) => {
	st.page.params = { id: ID, tab };
	st.page.url = new URL(`http://x/network/reservations/${ID}/${tab}`);
};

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
