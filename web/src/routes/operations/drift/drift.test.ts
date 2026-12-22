import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const driftListeners = new Set<(s: unknown) => void>();
vi.mock('../../../lib/stores/drift', async (orig) => ({
	...(await orig<typeof import('../../../lib/stores/drift')>()),
	onDrift: (f: (s: unknown) => void) => {
		driftListeners.add(f);
		return () => driftListeners.delete(f);
	}
}));
import Page from './+page.svelte';

const base = { rendered_equal: true, semantic_diff: [], live_sha256: 'aaa111', deployed_sha256: 'bbb222' };

it('no drift shows "No drift" and no Reconcile', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ ...base, drift: false }));
	render(Page);
	expect(await screen.findByText('No drift')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Reconcile' })).toBeNull();
});

it('drift shows the diff and both hashes; Reconcile needs the confirmation', async () => {
	const posts: (string | null)[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/drift')
			return Response.json({ ...base, drift: true, rendered_equal: false, semantic_diff: [{ subject: 'subnet 10.0.0.0/24', change: 'changed' }] });
		if (u.pathname === '/v1/reconcile') {
			posts.push(req.headers.get('If-Match'));
			return Response.json({ changed: true, head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] });
		}
		if (u.pathname === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h2"' } });
		return new Response(null, { status: 500 });
	});
	render(Page);
	expect(await screen.findByText(/subnet 10\.0\.0\.0\/24/)).toBeInTheDocument();
	expect(screen.getByText(/aaa111/)).toBeInTheDocument();
	expect(screen.getByText(/bbb222/)).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Reconcile' }));
	expect(posts).toEqual([]);
	await fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
	await vi.waitFor(() => expect(posts).toEqual(['"h2"']));
});

it('shows the id_counts line and a list of the id findings', async () => {
	vi.stubGlobal('fetch', async () =>
		Response.json({
			...base,
			drift: false,
			rendered_equal: false,
			id_counts: { 'W-id-missing': 128 },
			id_findings: [{ code: 'W-id-missing', id: 'host=01a2435d-53ed-7831-89f0-f4f9cf8e7975', line: 4 }]
		})
	);
	render(Page);
	expect(await screen.findByText(/W-id-missing: 128 \(expected before the first deployment that writes markers\)/)).toBeInTheDocument();
	expect(screen.getByText(/Id findings \(1\)/)).toBeInTheDocument();
	expect(screen.getByText(/line 4/)).toBeInTheDocument();
});

it('shows a Leases block: as_of, dhcpd status and the global lease findings', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/leases')
			return Response.json({ as_of: '2026-12-05T10:00:00Z', sync: null, dhcpd: { running: true, started_at: 'x', ready: true }, leases: [], findings: [{ code: 'L-clash', message: 'lease 10.0.0.5 clashes with a reservation', address: '10.0.0.5' }] });
		return Response.json({ ...base, drift: false });
	});
	render(Page);
	expect(await screen.findByRole('heading', { name: 'Leases' })).toBeInTheDocument();
	expect(await screen.findByText(/L-clash/)).toBeInTheDocument();
	expect(screen.getByText(/dhcpd: running/)).toBeInTheDocument();
	expect(screen.getByText(/as of/)).toBeInTheDocument();
});

it('shows the dhcpd server DUID in the Leases block when the sync has one', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/leases')
			return Response.json({ as_of: '2026-12-05T10:00:00Z', sync: { server_duid: '00:01:00:01:32:a6' }, dhcpd: { running: true, started_at: 'x', ready: true }, leases: [], findings: [] });
		return Response.json({ ...base, drift: false });
	});
	render(Page);
	expect(await screen.findByText('dhcpd server DUID 00:01:00:01:32:a6')).toBeInTheDocument();
});

it('dhcpd section: state, loaded_at, gate and the restart button', async () => {
	const dhcpd = { state: 'stale', started_at: '', file_changed_at: '', loaded_at: '2026-12-10T09:00:00Z', gate: { open: false, reason: 'dhcpd-died', since: '' } };
	vi.stubGlobal('fetch', async () => Response.json({ ...base, drift: false, dhcpd }));
	const { container } = render(Page);
	await screen.findByText('No drift');
	const sec = await vi.waitFor(() => {
		const s = container.querySelector('section.dhcpd');
		if (!s) throw new Error('no dhcpd section');
		return s;
	});
	expect(sec.textContent).toContain('State: stale');
	expect(sec.textContent).toContain(`Loaded at ${new Date('2026-12-10T09:00:00Z').toLocaleString()}`);
	expect(sec.textContent).toContain('Gate: closed (dhcpd died)');
	expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeInTheDocument();
});
it('dhcpd section: gate open', async () => {
	const dhcpd = { state: 'loaded', started_at: '', file_changed_at: '', loaded_at: '', gate: { open: true, reason: '', since: '' } };
	vi.stubGlobal('fetch', async () => Response.json({ ...base, drift: false, dhcpd }));
	const { container } = render(Page);
	await vi.waitFor(() => expect(container.querySelector('section.dhcpd')?.textContent).toContain('Gate: open'));
	expect(container.querySelector('section.dhcpd')?.textContent).toContain('Loaded at: not known');
});

it('dhcpd section follows the dhcpdLoad store (SSE refreshed)', async () => {
	const { dhcpdLoad } = await import('../../../lib/stores/drift');
	const mk = (state: string, open: boolean, reason: string) => ({ state, started_at: '', file_changed_at: '', loaded_at: '', gate: { open, reason, since: '' } });
	vi.stubGlobal('fetch', async () => Response.json({ ...base, drift: false, dhcpd: mk('stale', false, 'dhcpd-died') }));
	const { container } = render(Page);
	await vi.waitFor(() => expect(container.querySelector('section.dhcpd')?.textContent).toContain('State: stale'));
	expect(container.querySelector('section.dhcpd')?.textContent).toContain('Gate: closed (dhcpd died)');
	dhcpdLoad.set(mk('loaded', true, '') as never);
	await vi.waitFor(() => expect(container.querySelector('section.dhcpd')?.textContent).toContain('State: loaded'));
	expect(container.querySelector('section.dhcpd')?.textContent).toContain('Gate: open');
});

it('an unrecognised gate reason is shown in words, never raw', async () => {
	const dhcpd = { state: 'stale', started_at: '', file_changed_at: '', loaded_at: '', gate: { open: false, reason: 'RAW-REASON-xyz', since: '' } };
	vi.stubGlobal('fetch', async () => Response.json({ ...base, drift: false, dhcpd }));
	const { container } = render(Page);
	await vi.waitFor(() => expect(container.querySelector('section.dhcpd')?.textContent).toContain('Gate: closed (its state cannot be read)'));
	expect(container.querySelector('section.dhcpd')?.textContent).not.toContain('RAW-REASON');
});

it.each([
	['deploying', 'a deployment or restart is running'],
	['drift', 'dhcpd.conf was changed outside Mooring'],
	['events-unavailable', "Mooring cannot see dhcpd's events"]
])('gate reason %s is shown as %s', async (reason, words) => {
	const dhcpd = { state: 'stale', started_at: '', file_changed_at: '', loaded_at: '', gate: { open: false, reason, since: '' } };
	vi.stubGlobal('fetch', async () => Response.json({ ...base, drift: false, dhcpd }));
	const { container } = render(Page);
	await vi.waitFor(() => expect(container.querySelector('section.dhcpd')?.textContent).toContain(`Gate: closed (${words})`));
});

const reconcileBody = { changed: true, head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] };
function reconcileFetch(opts: { driftAfter?: 'clear' | 'fail'; posts?: string[]; gets?: string[] } = {}) {
	let reconciled = false;
	return async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/drift') {
			opts.gets?.push('drift');
			if (reconciled && opts.driftAfter === 'fail') return new Response(null, { status: 500 });
			if (reconciled) return Response.json({ ...base, drift: false });
			return Response.json({ ...base, drift: true, rendered_equal: false, semantic_diff: [{ subject: 'subnet 10.0.0.0/24', change: 'changed' }] });
		}
		if (u.pathname === '/v1/reconcile') {
			opts.posts?.push('x');
			reconciled = true;
			await new Promise((r) => setTimeout(r, 20));
			return Response.json(reconcileBody);
		}
		if (u.pathname === '/v1/draft') return Response.json(reconcileBody, { headers: { ETag: '"h2"' } });
		return new Response(null, { status: 500 });
	};
}
async function reconcileNow() {
	await fireEvent.click(await screen.findByRole('button', { name: 'Reconcile' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
}

it('after Reconcile the differences are read again and gone', async () => {
	vi.stubGlobal('fetch', reconcileFetch());
	render(Page);
	await reconcileNow();
	expect(await screen.findByText('No drift')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Reconcile' })).toBeNull();
	expect(screen.getByText('Recorded: the live file is the new base.')).toBeInTheDocument();
});

it('a failed re-read is said and the Recorded message stays', async () => {
	vi.stubGlobal('fetch', reconcileFetch({ driftAfter: 'fail' }));
	render(Page);
	await reconcileNow();
	expect(await screen.findByText(/Recorded: the live file is the new base/)).toBeInTheDocument();
	await vi.waitFor(() => expect(screen.getAllByRole('alert').length).toBeGreaterThan(0));
	expect(screen.getByText(/Recorded: the live file is the new base/)).toBeInTheDocument();
});

it('a drift event reads the page again', async () => {
	const gets: string[] = [];
	vi.stubGlobal('fetch', reconcileFetch({ gets }));
	render(Page);
	await screen.findByRole('button', { name: 'Reconcile' });
	expect(gets).toEqual(['drift']);
	driftListeners.forEach((f) => f(null));
	await vi.waitFor(() => expect(gets).toEqual(['drift', 'drift']));
});

it('two clicks send one request', async () => {
	const posts: string[] = [];
	vi.stubGlobal('fetch', reconcileFetch({ posts }));
	render(Page);
	await reconcileNow();
	const btn = screen.queryByRole('button', { name: 'Reconcile' });
	if (btn) await fireEvent.click(btn);
	await screen.findByText('No drift');
	expect(posts).toEqual(['x']);
});
