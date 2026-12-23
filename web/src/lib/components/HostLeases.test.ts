import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import { goto } from '$app/navigation';
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { page as pg } from '../testing-page.svelte';
import HostLeases from './HostLeases.svelte';

afterEach(() => vi.unstubAllGlobals());
const H = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
const lease = (address: string) => ({ id: 'lease=1', address, client_key: 'k', client_hostname: 'nas-01', subnet_id: '', starts: '2026-12-01T10:00:00Z', ends: null, statements: [] });

it('a failed leases read says so and does not claim to be empty', async () => {
	vi.stubGlobal('fetch', async () => {
		throw new TypeError('down');
	});
	pg.url = new URL('http://x/n/' + H + '/leases');
	render(HostLeases, { hostId: H });
	expect(await screen.findByText(/No answer from the API/)).toBeVisible();
	expect(screen.getByText('Could not be read.')).toBeVisible();
	expect(screen.queryByText('No leases for this reservation.')).toBeNull();
});

it('an empty answer says there are no leases', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ leases: [], page: { total: 0, offset: 0, limit: 25 } }));
	pg.url = new URL('http://x/n/' + H + '/leases');
	render(HostLeases, { hostId: H });
	expect(await screen.findByText('No leases for this reservation.')).toBeVisible();
});

it('a slow page 1 does not replace page 2, and the host is requested', async () => {
	let release: (r: Response) => void = () => {};
	let host = '';
	const body = (a: string) => Response.json({ leases: [lease(a)], page: { total: 60, offset: 0, limit: 25 } });
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		host = u.searchParams.get('host') ?? '';
		if (u.searchParams.get('offset') === '25') return body('192.0.2.2');
		return new Promise<Response>((res) => (release = res));
	});
	pg.url = new URL('http://x/n/' + H + '/leases');
	render(HostLeases, { hostId: H });
	await new Promise((r) => setTimeout(r, 5));
	pg.url = new URL('http://x/n/' + H + '/leases?offset=25');
	expect(await screen.findByText('192.0.2.2')).toBeVisible();
	release(body('192.0.2.1'));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByText('192.0.2.1')).toBeNull();
	expect(host).toBe(H);
});

it('paging keeps the subnet the reservation was opened from', async () => {
	const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8001';
	vi.stubGlobal('fetch', async () => Response.json({ leases: [lease('192.0.2.1')], page: { total: 60, offset: 0, limit: 25 } }));
	pg.url = new URL(`http://x/n/${H}/leases?from=${SN}`);
	render(HostLeases, { hostId: H });
	await fireEvent.click(await screen.findByRole('button', { name: /next/i }));
	const to = new URL(String(vi.mocked(goto).mock.lastCall![0]), 'http://x');
	expect(to.searchParams.get('from')).toBe(SN);
	expect(to.searchParams.get('offset')).toBe('25');
});
