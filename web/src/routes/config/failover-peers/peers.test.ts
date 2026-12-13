import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import Peers from './+page.svelte';

const A = 'failover-peer=01a2421f-1f6d-7173-ac8f-e711a9bf8350';
afterEach(() => vi.unstubAllGlobals());

it('lists peers by name, rows linking by id', async () => {
	let q = '';
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/failover-peers') {
			q = u.search;
			return Response.json({ failover_peers: [{ id: A, name: 'dhcp-failover', statements: [] }], page: { total: 1, offset: 0, limit: 50 } });
		}
		return new Response(null, { status: 500 });
	});
	render(Peers);
	expect(await screen.findByText('dhcp-failover')).toBeVisible();
	expect(document.querySelector(`a[href="/config/failover-peers/${A}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New failover peer' })).toHaveAttribute('href', '/config/failover-peers/new');
	expect(q).toContain('limit=');
});
