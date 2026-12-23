import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { tick } from 'svelte';
import { resetCatalogue } from '../../../../lib/stores/catalogue';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../lib/testing-page.svelte'));
import { page as st } from '../../../../lib/testing-page.svelte';
import Page from './+page.svelte';

const global = { options: [{ name: 'routers', op: 'option', value: '1' }], statements: [{ keyword: 'ddns-updates', text: 'ddns-updates on;' }], other: [{ kind: 'include', text: 'include "x";' }] };
beforeEach(() => {
	resetCatalogue();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (path === '/v1/global') return Response.json(global, { headers: { ETag: '"g1"' } });
		if (req.method === 'PUT' && path === '/v1/global/options/routers') return Response.json({ ...global, warnings: [{ check: 'C9', subject: 'routers', message: 'careful' }], effects: [] }, { headers: { ETag: '"g2"' } });
		if (path === '/v1/catalogue/parameters') return Response.json({ parameters: [{ name: 'ddns-updates', kind: 'parameter', type: { kind: 'text' }, allowed: [], no_effect: [], section: 'ddns' }] });
		if (path === '/v1/catalogue/options') return Response.json({ options: [{ space: 'dhcp', name: 'routers', code: 3, type: { kind: 'text' }, source: 'builtin', no_effect: [], section: 'other' }] });
		if (path === '/v1/impact') return Response.json({ notes: [] });
		if (path === '/v1/global/blocks') return Response.json({ blocks: [] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	st.params = { tab };
	st.url = new URL(`http://x/config/global/${tab}`);
};

it('a section shows its settings and options together, on one page', async () => {
	at('other');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
	expect(screen.getByRole('button', { name: '+ statement' })).toBeVisible();
	expect(screen.getByRole('button', { name: '+ option' })).toBeVisible();
	expect(screen.queryByText('ddns-updates')).toBeNull();
});

it('tab=other shows what Mooring does not edit', async () => {
	at('other');
	render(Page);
	expect(await screen.findByText('include "x";')).toBeVisible();
});

it('the tab links point at the tabbed routes', async () => {
	at('other');
	render(Page);
	const nav = await screen.findByRole('navigation', { name: 'Sections' });
	for (const t of ['server', 'leases', 'ddns', 'logging', 'other', 'blocks']) expect(nav.querySelector(`a[href="/config/global/${t}"]`)).not.toBeNull();
});

it('a warning of an option write shows on its section only and is gone after a look at another', async () => {
	at('other');
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/careful/)).toBeVisible();
	at('ddns');
	await screen.findByRole('button', { name: '+ statement' });
	expect(screen.queryByText(/careful/)).toBeNull();
	at('other');
	await screen.findByRole('button', { name: 'Edit routers' });
	expect(screen.queryByText(/careful/)).toBeNull();
});

const B = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
function withBlocks(reply: () => Response | Promise<Response>, list?: () => Promise<Response>) {
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (!req.url.includes('/blocks')) return inner(req);
		if (req.method === 'GET') return list ? list() : Response.json({ blocks: [{ id: B, kind: 'if', expr_text: 'known', body: [] }] }, { headers: { ETag: '"g1"' } });
		return reply();
	});
}
async function addBlock() {
	await fireEvent.click(await screen.findByRole('button', { name: '+ block' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
}

it('after a block write Global is read again: its options and its ETag', async () => {
	let ifMatch: string | null = null;
	let written = false;
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'PUT') ifMatch = req.headers.get('If-Match');
		// Somebody else changed an option before the block write: the page has to show it.
		if (written && req.method === 'GET' && new URL(req.url).pathname.endsWith('/v1/global')) return Response.json({ ...global, options: [...global.options, { name: 'theirs', op: 'option', value: '2' }] }, { headers: { ETag: '"g2"' } });
		return inner(req);
	});
	withBlocks(() => ((written = true), Response.json({ effects: [], warnings: [] }, { headers: { ETag: '"g2"' } })));
	at('blocks');
	render(Page);
	await screen.findByRole('navigation', { name: 'Sections' });
	await waitFor(() => expect(screen.getByRole('link', { name: /Other global settings/ })).toHaveTextContent('2'));
	await addBlock();
	await waitFor(() => expect(written).toBe(true));
	at('other');
	expect(await screen.findByRole('button', { name: 'Edit theirs' })).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Edit routers' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await waitFor(() => expect(ifMatch).toBe('"g2"'));
});

for (const back of [false, true]) {
	it(`a block write refused after the tab was left${back ? ' and shown again' : ''} is said`, async () => {
		let release: (r: Response) => void = () => {};
		let sent = false;
		withBlocks(() => new Promise<Response>((r) => ((release = r), (sent = true))));
		at('blocks');
		render(Page);
		await addBlock();
		await waitFor(() => expect(sent).toBe(true));
		at('ddns');
		await tick();
		if (back) {
			at('blocks');
			await tick();
		}
		release(Response.json({ status: 409, title: 'refused late' }, { status: 409 }));
		expect(await screen.findByText('The change to Global was not saved: refused late')).toBeVisible();
		await fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
		expect(screen.queryByText(/refused late/)).toBeNull();
	});
}

it('Blocks says Loading… until read', async () => {
	let release: (r: Response) => void = () => {};
	withBlocks(() => Response.json({}), () => new Promise<Response>((r) => (release = r)));
	at('blocks');
	render(Page);
	expect(await screen.findByText('Loading…')).toBeVisible();
	release(Response.json({ blocks: [] }));
	await waitFor(() => expect(screen.queryByText('Loading…')).toBeNull());
});
