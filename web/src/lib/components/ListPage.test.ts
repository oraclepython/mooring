import { cleanup, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { page as pg } from '../testing-page.svelte';
import ListPage from './ListPage.svelte';

const base = {
	title: 'Reservations', noun: 'reservations',
	fields: [{ name: 'q', label: 'Search', kind: 'text' as const }],
	columns: [{ key: 'name', label: 'Name' }],
	load: async () => ({ rows: [], total: 0, problem: null })
};
beforeEach(() => { pg.url = new URL('http://x/network/reservations?q=pc&offset=25&limit=50'); });
afterEach(cleanup);

it('shows CSV and dhcpd.conf links with the applied filters only', () => {
	render(ListPage, { ...base, exportPath: 'reservations', exportConf: true });
	const csv = screen.getByRole('link', { name: 'Export CSV' });
	const conf = screen.getByRole('link', { name: 'Export dhcpd.conf' });
	expect(csv.getAttribute('href')).toBe('/api/v1/reservations/export?format=csv&q=pc');
	expect(conf.getAttribute('href')).toBe('/api/v1/reservations/export?format=conf&q=pc');
	expect(csv.hasAttribute('download')).toBe(true);
	expect(conf.hasAttribute('download')).toBe(true);
});
it('shows only CSV without exportConf', () => {
	render(ListPage, { ...base, exportPath: 'leases' });
	expect(screen.getByRole('link', { name: 'Export CSV' })).toBeTruthy();
	expect(screen.queryByRole('link', { name: 'Export dhcpd.conf' })).toBeNull();
});
it('shows no export link without exportPath', () => {
	render(ListPage, base);
	expect(screen.queryByRole('link', { name: /Export/ })).toBeNull();
});
it('format changes the text, the row link still gets the raw row', async () => {
	pg.url = new URL('http://x/network/reservations');
	const hrefs: unknown[] = [];
	render(ListPage, {
		...base,
		load: async () => ({ rows: [{ name: 'raw', id: 7 }], total: 1, problem: null }),
		format: (_k: string, v: unknown) => `<${String(v)}>`,
		rowHref: (r: Record<string, unknown>) => { hrefs.push(r); return '/x/' + String(r.id); }
	});
	expect(await screen.findByText('<raw>')).toBeTruthy();
	expect(hrefs).toContainEqual({ name: 'raw', id: 7 });
});
