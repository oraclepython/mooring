import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import LeasesView from './LeasesView.svelte';

const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8001';
const base = { subnet_id: SN, first_seen: '2026-12-05T10:00:00Z', last_seen: '2026-12-05T10:00:00Z', statements: [] };
// the API sends absent strings as ""
const lease = (n: number, over: Record<string, unknown>) => ({
	...base,
	id: `lease=${n}`,
	address: `192.168.30.${n}`,
	client_key: `ck-${n}`,
	hardware: '',
	uid: '',
	client_hostname: '',
	...over
});

afterEach(() => vi.unstubAllGlobals());

it('names the client by hostname, else MAC, else uid, else a dash, in both tables', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (p === '/v1/leases')
			return Response.json({
				leases: [
					lease(1, { client_hostname: 'laptop', hardware: 'aa:bb:cc:00:00:01' }),
					lease(2, { hardware: 'aa:bb:cc:00:00:02' }),
					lease(3, { uid: '01:02:03' }),
					lease(4, {})
				],
				findings: []
			});
		return Response.json({
			leases: [
				lease(11, { client_hostname: 'old-host', hardware: 'aa:bb:cc:00:00:11', ended_at: '2026-12-04T10:00:00Z', end_state: 'expired' }),
				lease(12, { hardware: 'aa:bb:cc:00:00:12', ended_at: '2026-12-04T10:00:00Z' }),
				lease(13, { uid: '0a:0b', ended_at: '2026-12-04T10:00:00Z' }),
				lease(14, { ended_at: '2026-12-04T10:00:00Z' })
			]
		});
	});
	const { container } = render(LeasesView, { subnetId: SN });
	await vi.waitFor(() => expect(container.querySelectorAll('tbody tr').length).toBe(8));
	const clients = (table: number) =>
		[...container.querySelectorAll('table')[table].querySelectorAll('tbody tr')].map((r) => r.querySelectorAll('td')[1].textContent);
	expect(clients(0)).toEqual(['laptop', 'aa:bb:cc:00:00:02', '01:02:03', '—']);
	expect(clients(1)).toEqual(['old-host', 'aa:bb:cc:00:00:12', '0a:0b', '—']);
});

it('an active row links to Reserve device with the subnet and the lease; history rows do not', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (p === '/v1/leases') return Response.json({ leases: [lease(5, { hardware: 'ethernet aa:bb:cc:00:00:05' })], findings: [] });
		return Response.json({ leases: [lease(15, { ended_at: '2026-12-04T10:00:00Z' })] });
	});
	const { container } = render(LeasesView, { subnetId: SN });
	await vi.waitFor(() => expect(container.querySelectorAll('tbody tr').length).toBe(2));
	const links = [...container.querySelectorAll('a')].filter((a) => a.textContent === 'Reserve device');
	expect(links.length).toBe(1);
	expect(links[0].getAttribute('href')).toBe(`/network/reservations/new?parent=${encodeURIComponent(SN)}&lease=${encodeURIComponent('lease=5')}`);
	expect(container.querySelectorAll('table')[1].querySelector('a')).toBeNull();
});

const route = (leases: unknown[], hist: unknown[] = []) => async (req: Request) => {
	const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
	return p === '/v1/leases' ? Response.json({ leases, findings: [] }) : Response.json({ leases: hist });
};

it('a selected lease is scrolled into view', async () => {
	const scroll = vi.fn();
	Element.prototype.scrollIntoView = scroll;
	vi.stubGlobal('fetch', route([lease(5, {}), lease(6, {})]));
	render(LeasesView, { subnetId: SN, selected: 'lease=6' });
	await vi.waitFor(() => expect(scroll).toHaveBeenCalled());
	expect(scroll.mock.contexts[0]).toHaveAttribute('data-lease', 'lease=6');
});

it('a failed read says so, not "No active leases"', async () => {
	vi.stubGlobal('fetch', () => Promise.reject(new TypeError('offline')));
	render(LeasesView, { subnetId: SN });
	expect((await screen.findAllByText(/check the connection and reload/)).length).toBeGreaterThan(0);
	expect(screen.queryByText('No active leases')).toBeNull();
});

it('a selected lease that is not listed says so', async () => {
	vi.stubGlobal('fetch', route([lease(5, {})]));
	render(LeasesView, { subnetId: SN, selected: 'lease=99' });
	expect(await screen.findByText(/This lease is not in the list/)).toBeInTheDocument();
});

it('a slow answer for the previous subnet is dropped', async () => {
	const SN2 = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8002';
	let release: () => void = () => {};
	const gate = new Promise<void>((r) => (release = r));
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const slow = u.searchParams.get('subnet') === SN;
		if (slow) await gate;
		if (u.pathname === '/v1/leases') return Response.json({ leases: [lease(slow ? 1 : 2, {})], findings: [] });
		return Response.json({ leases: [] });
	});
	const { container, rerender } = render(LeasesView, { subnetId: SN });
	await rerender({ subnetId: SN2 });
	await vi.waitFor(() => expect(container.textContent).toContain('192.168.30.2'));
	release();
	await new Promise((r) => setTimeout(r, 20));
	expect(container.textContent).toContain('192.168.30.2');
	expect(container.textContent).not.toContain('192.168.30.1');
});

it('the not-listed note waits for a running reload', async () => {
	let release: () => void = () => {};
	const gate = new Promise<void>((r) => (release = r));
	let reads = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (p !== '/v1/leases') return Response.json({ leases: [] });
		if (++reads === 2) await gate;
		return Response.json({ leases: [lease(5, {})], findings: [] });
	});
	const { rerender } = render(LeasesView, { subnetId: SN, selected: 'lease=99', reloads: 0 });
	expect(await screen.findByText(/This lease is not in the list/)).toBeInTheDocument();
	await rerender({ reloads: 1 });
	await vi.waitFor(() => expect(screen.queryByText(/This lease is not in the list/)).toBeNull());
	release();
	expect(await screen.findByText(/This lease is not in the list/)).toBeInTheDocument();
});

it('a reload does not scroll again', async () => {
	const scroll = vi.fn();
	Element.prototype.scrollIntoView = scroll;
	vi.stubGlobal('fetch', route([lease(5, {}), lease(6, {})]));
	const { rerender } = render(LeasesView, { subnetId: SN, selected: 'lease=6', reloads: 0 });
	await vi.waitFor(() => expect(scroll).toHaveBeenCalledTimes(1));
	await rerender({ reloads: 1 });
	await new Promise((r) => setTimeout(r, 50));
	expect(scroll).toHaveBeenCalledTimes(1);
});

it('clicking the same lease again scrolls again', async () => {
	const scroll = vi.fn();
	Element.prototype.scrollIntoView = scroll;
	vi.stubGlobal('fetch', route([lease(5, {}), lease(6, {})]));
	const { rerender } = render(LeasesView, { subnetId: SN, selected: 'lease=6' });
	await vi.waitFor(() => expect(scroll).toHaveBeenCalledTimes(1));
	await rerender({ selected: null });
	await rerender({ selected: 'lease=6' });
	await vi.waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
});

it('a failed history read still says No active leases', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (p === '/v1/leases') return Response.json({ leases: [], findings: [] });
		return new Response('{"title":"boom","status":500}', { status: 500, headers: { 'content-type': 'application/problem+json' } });
	});
	render(LeasesView, { subnetId: SN });
	expect(await screen.findByText('No active leases')).toBeInTheDocument();
});

const many = (n: number) => Array.from({ length: n }, (_, i) => lease(i + 1, {}));
const rowsOf = (c: HTMLElement, table = 0) => c.querySelectorAll('table')[table]?.querySelectorAll('tbody tr').length ?? 0;
const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }));

it('active leases are paged, and a shorter list goes to its last page', async () => {
	let leases = many(30);
	vi.stubGlobal('fetch', async (req: Request) => route(leases)(req));
	const { container, rerender } = render(LeasesView, { subnetId: SN, reloads: 0 });
	expect(await screen.findByText('1–25 of 30')).toBeInTheDocument();
	expect(rowsOf(container)).toBe(25);
	await press('Next');
	expect(rowsOf(container)).toBe(5);
	leases = many(10);
	await rerender({ reloads: 1 });
	expect(await screen.findByText('1–10 of 10')).toBeInTheDocument();
	expect(rowsOf(container)).toBe(10);
});

it('the history is paged inside its details', async () => {
	vi.stubGlobal('fetch', route([], many(30)));
	const { container } = render(LeasesView, { subnetId: SN });
	expect(await screen.findByText('1–25 of 30')).toBeInTheDocument();
	expect(screen.getByText('History (30)')).toBeInTheDocument();
	expect(container.querySelector('details .pager')).not.toBeNull();
	await press('Next');
	expect(rowsOf(container)).toBe(5);
});

it('a selected lease on a later page is brought up and scrolled to, once', async () => {
	const scroll = vi.fn();
	Element.prototype.scrollIntoView = scroll;
	let leases = many(30);
	vi.stubGlobal('fetch', async (req: Request) => route(leases)(req));
	const { rerender } = render(LeasesView, { subnetId: SN, selected: 'lease=29', reloads: 0 });
	await vi.waitFor(() => expect(scroll).toHaveBeenCalledTimes(1));
	expect(scroll.mock.contexts[0]).toHaveAttribute('data-lease', 'lease=29');
	expect(screen.getByText('26–30 of 30')).toBeInTheDocument();
	await press('Prev');
	leases = [lease(31, {}), ...many(30)]; // a new order: the selection moves one row down, still on page 2
	await rerender({ reloads: 1 });
	expect(await screen.findByText('1–25 of 31')).toBeInTheDocument();
	await new Promise((r) => setTimeout(r, 50));
	expect(screen.getByText('1–25 of 31')).toBeInTheDocument();
	expect(scroll).toHaveBeenCalledTimes(1);
});
