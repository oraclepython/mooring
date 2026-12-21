import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { tick } from 'svelte';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import Page from './+page.svelte';

const S1 = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const S2 = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8399';
const mk = (id: string, network: string, netmask = '255.255.255.0') => ({ id, network, netmask, options: [], statements: [], pools: [], comments: [], parent: 'global', other: [] });
let held: Promise<Response> | null = null;
beforeEach(() => {
	held = null;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/subnets/${S1}`) return Response.json(mk(S1, '10.5.0.0/24'));
		if (path === `/v1/subnets/${S2}`) return held ?? Response.json(mk(S2, '10.6.0.0/24'));
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());

it('an id change shows the other subnet, never the first one', async () => {
	pg.params = { id: S1, tab: 'general' };
	pg.url = new URL(`http://x/network/subnets/${S1}/general`);
	render(Page);
	expect(await screen.findByRole('heading', { name: '10.5.0.0/24' })).toBeVisible();
	expect(screen.getByText('255.255.255.0')).toBeVisible();
	pg.params = { id: S2, tab: 'general' };
	await tick();
	expect(await screen.findByRole('heading', { name: '10.6.0.0/24' })).toBeVisible();
	await waitFor(() => expect(screen.getByLabelText('Parent')).toHaveValue('global'));
	expect(screen.queryByRole('heading', { name: '10.5.0.0/24' })).toBeNull();
});

it('before the second subnet answers nothing of the first one shows', async () => {
	let release: (r: Response) => void = () => {};
	held = new Promise<Response>((r) => (release = r));
	pg.params = { id: S1, tab: 'general' };
	pg.url = new URL(`http://x/network/subnets/${S1}/general`);
	render(Page);
	expect(await screen.findByRole('heading', { name: '10.5.0.0/24' })).toBeVisible();
	expect(screen.getByText('255.255.255.0')).toBeVisible();
	pg.params = { id: S2, tab: 'general' };
	await tick();
	await new Promise((r) => setTimeout(r, 30));
	expect(screen.queryByRole('heading', { name: '10.5.0.0/24' })).toBeNull();
	expect(screen.queryByText('255.255.255.0')).toBeNull();
	release(Response.json(mk(S2, '10.6.0.0/24', '255.255.240.0')));
	expect(await screen.findByRole('heading', { name: '10.6.0.0/24' })).toBeVisible();
	expect(await screen.findByText('255.255.240.0')).toBeVisible();
});
