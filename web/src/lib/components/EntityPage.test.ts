import { render, screen, waitFor, fireEvent } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { tick } from 'svelte';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../testing-page.svelte';
import Harness from './EntityPageHarness.svelte';

const G = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
let group: Record<string, unknown>;
let calls: { method: string; path: string; ifMatch: string | null }[];
let patchReply: () => Response;
beforeEach(() => {
	group = { id: G, name: 'phones', options: [{ name: 'routers', op: 'option', value: '1.1.1.1' }], statements: [], other: [] };
	calls = [];
	patchReply = () => Response.json({ ...group, effects: [], warnings: [{ check: 'C1', id: G, subject: 'phones', message: 'careful' }] });
	vi.mocked(goto).mockClear();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		calls.push({ method: req.method, path, ifMatch: req.headers.get('If-Match') });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/groups/${G}` && req.method === 'GET') return Response.json(group);
		if (path === `/v1/groups/${G}` && req.method === 'PATCH') return patchReply();
		if (path === `/v1/groups/${G}` && req.method === 'DELETE') return Response.json({ effects: [], warnings: [] });
		if (path === `/v1/groups/${G}/blocks`) return Response.json({ blocks: [] });
		if (path === '/v1/classes') return Response.json({ classes: [] });
		return new Response(null, { status: 404 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: G, tab };
	pg.url = new URL(`http://x/config/groups/${G}/${tab}`);
};

it('loads the entity, shows the title and the tab row with counts', async () => {
	at('general');
	render(Harness);
	expect(await screen.findByRole('heading', { name: 'phones' })).toBeVisible();
	const nav = screen.getByRole('navigation', { name: 'Sections' });
	for (const l of ['General', 'Options', 'Statements', 'Blocks', 'Other', 'History']) expect(nav).toHaveTextContent(l);
	expect(nav.querySelector(`a[href="/config/groups/${G}/options"]`)).toHaveTextContent('1');
});

it('a 404 shows the problem', async () => {
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes('/draft') ? Response.json({}, { headers: { ETag: '"d1"' } }) : Response.json({ status: 404, title: 'no such group' }, { status: 404 })));
	at('general');
	render(Harness);
	expect(await screen.findByText(/no such group/)).toBeVisible();
});

it('Save PATCHes with the ETag; the warning shows on General and clears on another tab', async () => {
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	expect(await screen.findByText(/careful/)).toBeVisible();
	const p = calls.find((c) => c.method === 'PATCH');
	expect(p).toMatchObject({ path: `/v1/groups/${G}`, ifMatch: '"d1"' });
	at('options');
	await tick();
	await waitFor(() => expect(screen.queryByText(/careful/)).toBeNull());
});

it('a PATCH problem is returned to the snippet', async () => {
	patchReply = () => Response.json({ status: 400, title: 'bad name' }, { status: 400 });
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	expect(await screen.findByText(/bad name/)).toBeVisible();
});

it('Delete asks, sends DELETE and goes to deleteTo', async () => {
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	expect(screen.getByText('Delete group phones?')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await waitFor(() => expect(goto).toHaveBeenCalledWith('/config/groups'));
	expect(calls.find((c) => c.method === 'DELETE')).toMatchObject({ path: `/v1/groups/${G}`, ifMatch: '"d1"' });
});

it('the other tab shows None when empty and the items otherwise', async () => {
	at('other');
	const r = render(Harness);
	expect(await screen.findByText('None')).toBeVisible();
	r.unmount();
	group.other = [{ kind: 'filename', text: 'pxe.0' }];
	render(Harness);
	expect(await screen.findByText('pxe.0')).toBeVisible();
});

it('the blocks tab fetches the blocks', async () => {
	at('blocks');
	render(Harness);
	await waitFor(() => expect(calls.some((c) => c.path === `/v1/groups/${G}/blocks`)).toBe(true));
});
