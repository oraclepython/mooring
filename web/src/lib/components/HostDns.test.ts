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
	expect(screen.queryByRole('button', { name: 'Next' })).toBeNull(); // no pager at total 0
});

function stubPages(total: number) {
	const urls: URL[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		const offset = Number(u.searchParams.get('offset'));
		return Response.json({ items: offset < total ? [f(`at${offset}.z`)] : [], next: '', page: { total, offset, limit: 25, next: '' } });
	});
	return urls;
}
const asked = (u: URL) => Object.fromEntries(u.searchParams);

it('pages by offset; another reservation starts at the first page with the usual size', async () => {
	const urls = stubPages(60);
	const view = render(HostDns, { hostId: H });
	expect(await screen.findByText('at0.z')).toBeVisible();
	expect(screen.getByText('1–25 of 60')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(await screen.findByText('at25.z')).toBeVisible();
	expect(asked(urls[1])).toEqual({ host: H, open: 'false', limit: '25', offset: '25' });
	await fireEvent.change(screen.getByLabelText('Per page'), { target: { value: '10' } });
	await vi.waitFor(() => expect(asked(urls.at(-1)!)).toEqual({ host: H, open: 'false', limit: '10', offset: '0' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await vi.waitFor(() => expect(asked(urls.at(-1)!).offset).toBe('10'));
	const n = urls.length;
	await view.rerender({ hostId: H + 'x' });
	await vi.waitFor(() => expect(urls.length).toBeGreaterThan(n));
	expect(urls.slice(n).map(asked)).toEqual([{ host: H + 'x', open: 'false', limit: '25', offset: '0' }]);
});

it('a page past the end goes to the last page', async () => {
	let total = 60;
	const urls: URL[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		const offset = Number(u.searchParams.get('offset'));
		return Response.json({ items: offset < total ? [f(`at${offset}.z`)] : [], next: '', page: { total, offset, limit: 25, next: '' } });
	});
	render(HostDns, { hostId: H });
	await screen.findByText('at0.z');
	total = 20;
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await vi.waitFor(() => expect(urls.map((u) => u.searchParams.get('offset'))).toEqual(['0', '25', '0']));
	expect(await screen.findByText('1–20 of 20')).toBeVisible();
	expect(screen.getByText('at0.z')).toBeVisible();
});
