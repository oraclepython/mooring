import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import HostDns from './HostDns.svelte';

afterEach(() => vi.unstubAllGlobals());
const H = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
const f = (name: string) => ({ id: name, zone: 'z', name, type: 'A', value: '192.0.2.21', kind: 'unattributed', detail: '', host_id: H, first_seen: '2026-12-01T10:00:00Z', last_seen: '2026-12-01T10:00:00Z', resolved_at: null, removable: false });

it('a failed first read says so: no empty table text, no "0 findings"', async () => {
	vi.stubGlobal('fetch', async () => {
		throw new TypeError('down');
	});
	render(HostDns, { hostId: H });
	expect(await screen.findByText(/No answer from the API/)).toBeVisible();
	expect(screen.getByText('Could not be read.')).toBeVisible();
	expect(screen.queryByText('No DNS findings for this reservation.')).toBeNull();
	expect(screen.queryByText('0 findings')).toBeNull();
});

it('More asks for the findings before the cursor and appends them; it is disabled while reading', async () => {
	const urls: URL[] = [];
	let release: (r: Response) => void = () => {};
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		if (u.searchParams.get('before')) return new Promise<Response>((res) => (release = res));
		return Response.json({ items: [f('one.z')], next: 'cur1', page: { total: 2, next: 'cur1' } });
	});
	render(HostDns, { hostId: H });
	expect(await screen.findByText('one.z')).toBeVisible();
	expect(screen.getByText('2 findings')).toBeVisible();
	const more = screen.getByRole('button', { name: 'More' });
	await fireEvent.click(more);
	expect(urls[1].searchParams.get('before')).toBe('cur1');
	expect(urls[1].searchParams.get('host')).toBe(H);
	expect(urls[1].searchParams.get('open')).toBe('false');
	expect(screen.getByRole('button', { name: 'More' })).toBeDisabled();
	release(Response.json({ items: [f('two.z')], next: '', page: { total: 2, next: '' } }));
	expect(await screen.findByText('two.z')).toBeVisible();
	expect(screen.getByText('one.z')).toBeVisible();
	expect(screen.queryByRole('button', { name: 'More' })).toBeNull();
});
