import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './[id]/[tab]/+page.svelte';
import New from './new/+page.svelte';

const S = 'option-space=01a2421f-1f6d-7173-ac8f-e711a9bf8340';
const D = 'option-def=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const space = { id: S, name: 'site', code_width: 1, length_width: 1, hash_size: 17, comments: [] };
let patches: { url: string; body: any }[] = [];
let defQueries: string[] = [];
beforeEach(() => {
	patches = [];
	defQueries = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const path = decodeURIComponent(u.pathname);
		if (req.method === 'PATCH') {
			patches.push({ url: path, body: await req.json() });
			return Response.json({ ...space, effects: [], warnings: [] }, { headers: { ETag: '"d2"' } });
		}
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === '/v1/option-definitions') {
			defQueries.push(decodeURIComponent(u.search));
			return Response.json({ option_definitions: [{ id: D, key: 'site.vendor', code: 12, format: 'text' }], page: { total: 1, offset: 0, limit: 50 } });
		}
		if (path === `/v1/option-spaces/${S}`) return Response.json(space);
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: S, tab };
	pg.url = new URL(`http://x/config/option-spaces/${S}/${tab}`);
};

it('General shows the space', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'site' })).toBeVisible();
	expect(await screen.findByLabelText('Hash size')).toHaveValue(17);
});

it('a hash size change is one PATCH', async () => {
	at('general');
	render(Page);
	await fireEvent.input(await screen.findByLabelText('Hash size'), { target: { value: '31' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(patches.length).toBe(1));
	expect(patches[0]).toEqual({ url: `/v1/option-spaces/${S}`, body: { hash_size: 31 } });
});

it('the Definitions tab asks for this space and links each definition', async () => {
	at('definitions');
	render(Page);
	expect(await screen.findByText('site.vendor')).toBeVisible();
	expect(defQueries[0]).toContain(`space=${S}`);
	expect(defQueries[0]).toContain('limit=');
	expect(document.querySelector(`a[href="/config/option-defs/${D}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New definition' })).toHaveAttribute('href', '/config/option-defs/new');
});

it('the new page has a crumb back to the list', async () => {
	pg.params = {};
	pg.url = new URL('http://x/config/option-spaces/new');
	render(New);
	expect(await screen.findByRole('heading', { name: 'New option space' })).toBeVisible();
	expect(screen.getByRole('link', { name: 'Option spaces' })).toHaveAttribute('href', '/config/option-spaces');
});
