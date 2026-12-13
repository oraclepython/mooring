import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './[id]/[tab]/+page.svelte';
import New from './new/+page.svelte';

const Z = 'zone=01a2421f-1f6d-7173-ac8f-e711a9bf8322';
const K = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
const zone = { id: Z, name: 'example.test.', primary: ['192.0.2.53'], secondary: [], key: K, key_name: 'ddns-key', parent: 'global', comments: [] };
let patches: { url: string; body: any }[] = [];
beforeEach(() => {
	patches = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'PATCH') {
			patches.push({ url: path, body: await req.json() });
			return Response.json({ ...zone, effects: [], warnings: [] }, { headers: { ETag: '"d2"' } });
		}
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === '/v1/keys') return Response.json({ keys: [{ id: K, name: 'ddns-key' }] });
		if (path === `/v1/zones/${Z}`) return Response.json(zone);
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: Z, tab };
	pg.url = new URL(`http://x/config/zones/${Z}/${tab}`);
};

it('General shows the zone', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'example.test.' })).toBeVisible();
	expect(await screen.findByDisplayValue('192.0.2.53')).toBeVisible();
	expect(screen.getByRole('link', { name: 'History' })).toBeVisible();
});

it('a primary change is one PATCH', async () => {
	at('general');
	render(Page);
	await fireEvent.input(await screen.findByLabelText('Primary'), { target: { value: '192.0.2.54' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(patches.length).toBe(1));
	expect(patches[0].url).toBe(`/v1/zones/${Z}`);
	expect(patches[0].body).toEqual({ primary: ['192.0.2.54'] });
});

it('the new page has a crumb back to the list', async () => {
	pg.params = {};
	pg.url = new URL('http://x/config/zones/new');
	render(New);
	expect(await screen.findByRole('heading', { name: 'New zone' })).toBeVisible();
	expect(screen.getByRole('link', { name: 'Zones' })).toHaveAttribute('href', '/config/zones');
});
