import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import Page from './+page.svelte';

const P = 'failover-peer=01a2421f-1f6d-7173-ac8f-e711a9bf8350';
const peer = { id: P, name: 'dhcp-failover', parent: 'global', statements: [{ text: 'primary' }, { text: 'port 647' }], comments: [], other: [] };
let patches: { url: string; body: unknown }[] = [];
beforeEach(() => {
	patches = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'PATCH') {
			patches.push({ url: path, body: await req.json() });
			return Response.json({ ...peer, changed: true }, { headers: { ETag: '"d2"' } });
		}
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/failover-peers/${P}`) return Response.json(peer);
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: P, tab };
	pg.url = new URL(`http://x/config/failover-peers/${P}/${tab}`);
};

it('General shows the statements one per row', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'dhcp-failover' })).toBeVisible();
	expect(await screen.findByDisplayValue('primary')).toBeVisible();
	expect(screen.getByDisplayValue('port 647')).toBeVisible();
});

it('editing one row sends all rows', async () => {
	at('general');
	render(Page);
	await fireEvent.input(await screen.findByDisplayValue('port 647'), { target: { value: 'port 648' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(patches.length).toBe(1));
	expect(patches[0].url).toBe(`/v1/failover-peers/${P}`);
	expect(patches[0].body).toEqual({ statements: [{ text: 'primary' }, { text: 'port 648' }] });
});

it('a rename sends the name only', async () => {
	at('general');
	render(Page);
	await fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'ha' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(patches.length).toBe(1));
	expect(patches[0].body).toEqual({ name: 'ha' });
});

it('an entity queued in the batch (GET 404) shows what was queued and no Apply button', async () => {
	const { batch } = await import('../../../../../lib/stores/batch');
	batch.set([{ method: 'POST', path: '/v1/failover-peers', body: { id: P, name: 'queued-ha', statements: [{ text: 'primary' }, { text: 'port 647' }] } }]);
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({ status: 404, title: 'not found' }, { status: 404 });
	});
	at('general');
	render(Page);
	expect(await screen.findByDisplayValue('queued-ha')).toBeVisible();
	expect(screen.getByDisplayValue('primary')).toBeVisible();
	expect(screen.getByDisplayValue('port 647')).toBeVisible();
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).toBeNull();
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeVisible();
	batch.set([]);
});
