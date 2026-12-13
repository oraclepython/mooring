import { render } from '@testing-library/svelte';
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
