import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { tick } from 'svelte';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import Page from './+page.svelte';

const H1 = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
const H2 = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8296';
let tracked = true;
const mk = (id: string, name: string, mac = 'aa:bb:cc:00:00:01') => ({
	id,
	name,
	mac,
	fixed_addresses: [],
	options: [],
	statements: [],
	parent: 'global',
	other: [],
	lifecycle: { tracked, last_seen: null, last_mac: null, state: tracked ? 'active' : 'not_tracked', stale_at: null, delete_at: null, watch_id: tracked ? 'watch=1' : null }
});
let held: Promise<Response> | null = null;
beforeEach(() => {
	held = null;
	tracked = true;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (req.method === 'DELETE' && path === '/v1/watches/watch=1') {
			tracked = false;
			return new Response(null, { status: 204 });
		}
		if (path === `/v1/reservations/${H1}`) return Response.json(mk(H1, 'nas-01'));
		if (path === `/v1/reservations/${H2}`) return held ?? Response.json(mk(H2, 'nas-02'));
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (id: string, tab: string) => {
	pg.params = { id, tab };
	pg.url = new URL(`http://x/network/reservations/${id}/${tab}`);
};

it('an id change shows the other reservation', async () => {
	at(H1, 'general');
	render(Page);
	expect(await screen.findByRole('heading', { name: /nas-01/ })).toBeVisible();
	at(H2, 'general');
	await tick();
	expect(await screen.findByRole('heading', { name: /nas-02/ })).toBeVisible();
	await waitFor(() => expect(screen.getByLabelText('Name')).toHaveValue('nas-02'));
	expect(screen.queryByRole('heading', { name: /nas-01/ })).toBeNull();
});

it('untracking keeps text typed on General', async () => {
	at(H1, 'general');
	render(Page);
	const cid = await screen.findByLabelText('Client ID');
	await fireEvent.input(cid, { target: { value: 'typed-text' } });
	at(H1, 'lifecycle');
	await tick();
	await fireEvent.click(await screen.findByRole('button', { name: 'Untrack' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Yes, untrack' }));
	expect(await screen.findByRole('button', { name: 'Track' })).toBeVisible();
	at(H1, 'general');
	await tick();
	expect(screen.getByLabelText('Client ID')).toBe(cid);
	expect(screen.getByLabelText('Client ID')).toHaveValue('typed-text');
});

it('before the second reservation answers nothing of the first one shows', async () => {
	let release: (r: Response) => void = () => {};
	held = new Promise<Response>((r) => (release = r));
	at(H1, 'general');
	render(Page);
	expect(await screen.findByRole('heading', { name: /nas-01/ })).toBeVisible();
	expect(screen.getByLabelText('MAC address')).toHaveValue('aa:bb:cc:00:00:01');
	at(H2, 'general');
	await tick();
	await new Promise((r) => setTimeout(r, 30));
	expect(screen.queryByRole('heading', { name: /nas-01/ })).toBeNull();
	expect(screen.queryByDisplayValue('aa:bb:cc:00:00:01')).toBeNull();
	release(Response.json({ ...mk(H2, 'nas-02', 'aa:bb:cc:00:00:02') }));
	expect(await screen.findByRole('heading', { name: /nas-02/ })).toBeVisible();
	await waitFor(() => expect(screen.getByLabelText('MAC address')).toHaveValue('aa:bb:cc:00:00:02'));
});
