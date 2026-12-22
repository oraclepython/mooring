import { cleanup, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { page as pg } from '../../../lib/testing-page.svelte';
import { mooring } from '../../../lib/stores/mooring';
import Page from './+page.svelte';

const set = (time_display: 'local' | 'utc') => mooring.set({ settings: { time_display } } as never);
let leaseGets = 0;
beforeEach(() => {
	pg.url = new URL('http://x/network/leases');
	leaseGets = 0;
	set('local');
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/leases') {
			leaseGets++;
			return Response.json({
				leases: [
					{ id: 'a', address: '10.0.0.5', hardware: 'aa:bb:cc:dd:ee:ff', client_hostname: 'pc', ends: '2026-12-21T10:00:00Z' },
					{ id: 'b', address: '10.0.0.6' }
				],
				page: { total: 2, offset: 0, limit: 25 }
			});
		}
		return Response.json({ items: [], subnets: [] });
	});
});
afterEach(() => { cleanup(); mooring.set(null); });

it('a change of the time display changes the Ends column without a new request', async () => {
	render(Page);
	expect(await screen.findByText('10.0.0.5')).toBeTruthy();
	expect(screen.queryByText(/UTC$/)).toBeNull();
	const n = leaseGets;
	set('utc');
	expect(await screen.findByText(/ UTC$/)).toBeTruthy();
	expect(leaseGets).toBe(n);
});

it('a lease without an end shows never', async () => {
	render(Page);
	expect(await screen.findByText('never')).toBeTruthy();
});
