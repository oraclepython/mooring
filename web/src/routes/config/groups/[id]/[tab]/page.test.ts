import { render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import Page from './+page.svelte';

const G = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const H = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8340';
const G2 = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8331';
const group = {
	id: G, name: 'kids', parent: 'global',
	options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }], statements: [], comments: [], other: [],
	members: [{ kind: 'host', id: H, name: 'tv' }, { kind: 'group', id: G2, name: 'inner' }]
};
beforeEach(() => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/groups/${G}`) return Response.json(group);
		if (path === '/v1/classes') return Response.json({ classes: [] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: G, tab };
	pg.url = new URL(`http://x/config/groups/${G}/${tab}`);
};

it('General shows the name and parent', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'kids' })).toBeVisible();
	expect(await screen.findByDisplayValue('global')).toBeVisible();
});

it('Members lists a host and a nested group as links by id', async () => {
	at('members');
	render(Page);
	expect(await screen.findByRole('link', { name: 'tv' })).toHaveAttribute('href', `/network/reservations/${H}/general`);
	expect(screen.getByRole('link', { name: 'inner' })).toHaveAttribute('href', `/config/groups/${G2}/general`);
	expect(screen.getByText('Members move by their own Parent field')).toBeVisible();
});

it('Options shows the option editor', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
});
