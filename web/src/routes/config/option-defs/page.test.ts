import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './[id]/[tab]/+page.svelte';
import New from './new/+page.svelte';

const D = 'option-def=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const def = { id: D, key: 'site.vendor', space: 'site', name: 'vendor', code: 12, format: 'text', comments: [] };
let patches: { url: string; body: any }[] = [];
beforeEach(() => {
	patches = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'PATCH') {
			patches.push({ url: path, body: await req.json() });
			return Response.json({ ...def, effects: [], warnings: [] }, { headers: { ETag: '"d2"' } });
		}
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === '/v1/option-spaces') return Response.json({ option_spaces: [{ id: 'option-space=x', name: 'site' }] });
		if (path === `/v1/option-definitions/${D}`) return Response.json(def);
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: D, tab };
	pg.url = new URL(`http://x/config/option-defs/${D}/${tab}`);
};

it('General shows the definition under its key', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'site.vendor' })).toBeVisible();
	expect(await screen.findByDisplayValue('text')).toBeVisible();
	expect(screen.getByRole('link', { name: 'History' })).toBeVisible();
});

it('a format change is one PATCH', async () => {
	at('general');
	render(Page);
	await fireEvent.input(await screen.findByLabelText('Format'), { target: { value: 'string' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(patches.length).toBe(1));
	expect(patches[0].url).toBe(`/v1/option-definitions/${D}`);
	expect(patches[0].body).toEqual({ format: 'string' });
});

it('the new page has a crumb back to the list', async () => {
	pg.params = {};
	pg.url = new URL('http://x/config/option-defs/new');
	render(New);
	expect(await screen.findByRole('heading', { name: 'New option definition' })).toBeVisible();
	expect(screen.getByRole('link', { name: 'Option definitions' })).toHaveAttribute('href', '/config/option-defs');
});
