import { render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import Overview from './+page.svelte';
import { draft } from '../lib/stores/draft';
import { dhcpdLoad, drift } from '../lib/stores/drift';

const dep = (id: string, status: string) => ({ id, revision_id: 'r', status, rendered_sha256: 'x', problems: [], started: '2026-12-10T10:00:00Z' });
const ev = (n: number) => ({ seq: n, id: 'e' + n, type: 'dhcpack', time: '2026-12-10T10:00:00Z', source: 'log', ip: '10.0.0.' + n, mac: '', name: 'host' + n, line: '', detail: {}, received_at: '2026-12-10T10:00:00Z' });
let calls: string[] = [];
function mock(fail: string[] = []) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push(u.pathname + u.search);
		if (fail.includes(u.pathname)) return Response.json({ status: 500, title: 'Boom ' + u.pathname }, { status: 500, headers: { 'Content-Type': 'application/problem+json' } });
		if (u.pathname === '/v1/dns/findings') return Response.json({ items: [{ id: 'f1', kind: 'dynamic_leftover', name: 'dyn-1.lan.', zone: 'lan.' }], next: '' });
		if (u.pathname === '/v1/lifecycle') return Response.json({ items: [], counts: { active: 5, stale: 2, not_tracked: 0, never_seen: 0 } });
		if (u.pathname === '/v1/deployments') return Response.json({ deployments: [1, 2, 3, 4, 5, 6, 7].map((n) => dep('d' + n, n === 2 ? 'failed' : 'applied')).slice(0, Number(u.searchParams.get('limit') ?? 7)) });
		if (u.pathname === '/v1/dhcp-events') return Response.json({ items: [ev(1), ev(2)], next: '', subscriber: { connected: true } });
		if (u.pathname === '/v1/subnets') return Response.json({ subnets: [{ id: 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310', network: '10.5.0.0/24', usage: { size: 256, pool: 20, reserved: 2, leased: 3 } }], page: { total: 1, offset: 0, limit: 10 } });
		return new Response(null, { status: 500 });
	});
}
beforeEach(() => {
	calls = [];
	draft.set({ changes: 3, warnings: 1 });
	drift.set(null);
	dhcpdLoad.set({ state: 'loaded', gate: { open: true, reason: '' } } as never);
});
afterEach(() => vi.unstubAllGlobals());

it('renders the cards from stores and four GETs', async () => {
	mock();
	render(Overview);
	expect(screen.getByText('running, config loaded')).toBeInTheDocument();
	expect(screen.getByText('in sync')).toBeInTheDocument();
	expect(screen.getByText('3 changes')).toBeInTheDocument();
	expect(await screen.findByText('Open DNS findings')).toBeInTheDocument();
	expect(await screen.findByText('Stale hosts')).toBeInTheDocument();
	expect(await screen.findByText('host2')).toBeInTheDocument();
	expect(screen.getAllByText('applied')).toHaveLength(4);
	expect(screen.getByText('failed')).toBeInTheDocument();
	expect(calls).toHaveLength(5);
	expect(calls.find((c) => c.startsWith('/v1/dns/findings'))).toContain('open=true');
	expect(calls.find((c) => c.startsWith('/v1/dns/findings'))).toContain('limit=5');
	expect(await screen.findByText('dyn-1.lan.')).toBeInTheDocument();
});
it('asks the backend for the five newest deployments only', async () => {
	mock();
	render(Overview);
	expect(await screen.findByText('failed')).toBeInTheDocument();
	expect(calls.find((c) => c.startsWith('/v1/deployments'))).toBe('/v1/deployments?limit=5');
});
it('a failing call shows its error in that card only', async () => {
	mock(['/v1/deployments']);
	render(Overview);
	expect(await screen.findByText('Boom /v1/deployments')).toBeInTheDocument();
	expect(await screen.findByText('host1')).toBeInTheDocument();
	expect(screen.getByText('Open DNS findings')).toBeInTheDocument();
	expect(screen.getAllByRole('alert')).toHaveLength(1);
});

it('the subnet usage card lists a subnet with its numbers and links to it', async () => {
	mock();
	render(Overview);
	const link = await screen.findByRole('link', { name: '10.5.0.0/24' });
	expect(link).toHaveAttribute('href', '/network/subnets/subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310/general');
	expect(screen.getByText('3 leased · 2 reserved of 256')).toBeInTheDocument();
	expect(calls.find((c) => c.startsWith('/v1/subnets'))).toContain('limit=10');
	expect(screen.queryByText(/more$/)).not.toBeInTheDocument();
});
