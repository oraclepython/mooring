import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import { batch } from '../../../../../lib/stores/batch';
import { tick } from 'svelte';
import Page from './+page.svelte';

const pool = {
	id: PL,
	key: '192.168.35.10-192.168.35.20',
	subnet: SN,
	subnet_label: '10.5.0.0_24',
	ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }],
	permits: [],
	failover_peer: '',
	options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }],
	statements: [],
	comments: [],
	parent: SN,
	other: []
};
beforeEach(() => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/pools/${PL}`) return Response.json(pool);
		if (path === '/v1/classes') return Response.json({ classes: [] });
		if (path === '/v1/failover-peers') return Response.json({ failover_peers: [] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: PL, tab };
	pg.url = new URL(`http://x/network/pools/${PL}/${tab}`);
};

it('tab=options shows the options editor', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
});

it('tab=general links to the subnet and shows Other', async () => {
	at('general');
	render(Page);
	const link = await screen.findByRole('link', { name: '10.5.0.0_24' });
	expect(link).toHaveAttribute('href', `/network/subnets/${SN}/general`);
	expect(screen.getByText('Not edited by Mooring')).toBeInTheDocument();
});

it('the tab links point at the tabbed routes', async () => {
	at('general');
	render(Page);
	const nav = await screen.findByRole('navigation', { name: 'Sections' });
	await screen.findByRole('link', { name: '10.5.0.0_24' });
	for (const t of ['general', 'options', 'statements', 'blocks', 'history']) expect(nav.querySelector(`a[href="/network/pools/${PL}/${t}"]`)).not.toBeNull();
});

it('the step state follows the URL: leaving ?step=0 for another tab ends step mode', async () => {
	batch.set([{ method: 'PUT', path: `/v1/pools/${PL}/options/routers`, body: { value: '10.5.0.9' }, form: `/network/pools/${PL}/options?edit=option:routers` }]);
	at('options');
	pg.url = new URL(`http://x/network/pools/${PL}/options?step=0`);
	render(Page);
	expect(await screen.findByText('Editing batch step 1')).toBeVisible();
	at('general');
	await tick();
	expect(await screen.findByLabelText('Low')).toBeVisible();
	expect(screen.queryByText('Editing batch step 1')).toBeNull();
	batch.set([]);
});

const PL2 = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8399';
it('an id change shows the other pool, never the first one', async () => {
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/pools/${PL2}`) return Response.json({ ...pool, id: PL2, key: '192.168.36.10-192.168.36.20', ranges: [{ low: '192.168.36.10', high: '192.168.36.20' }] });
		return inner(req);
	});
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeVisible();
	pg.params = { id: PL2, tab: 'general' };
	await tick();
	expect(await screen.findByRole('heading', { name: '192.168.36.10-192.168.36.20' })).toBeVisible();
	await waitFor(() => expect(screen.getByLabelText('Low')).toHaveValue('192.168.36.10'));
	expect(screen.queryByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeNull();
});

it('a write answer shows only on its tab', async () => {
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/pools/${PL}` && req.method === 'PATCH') return Response.json({ ...pool, effects: [], warnings: [{ check: 'C1', id: PL, subject: 'p', message: 'careful' }] });
		return inner(req);
	});
	at('general');
	render(Page);
	await fireEvent.input(await screen.findByLabelText('Low'), { target: { value: '192.168.35.11' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/careful/)).toBeVisible();
	at('options');
	await tick();
	await waitFor(() => expect(screen.queryByText(/careful/)).toBeNull());
});

it('before the second pool answers nothing of the first one shows', async () => {
	const inner = fetch;
	let release: (r: Response) => void = () => {};
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/pools/${PL2}`) return new Promise<Response>((r) => (release = r));
		return inner(req);
	});
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeVisible();
	pg.params = { id: PL2, tab: 'general' };
	await tick();
	await new Promise((r) => setTimeout(r, 30));
	expect(screen.queryByRole('heading', { name: '192.168.35.10-192.168.35.20' })).toBeNull();
	expect(screen.queryByDisplayValue('192.168.35.10')).toBeNull();
	release(Response.json({ ...pool, id: PL2, key: '192.168.36.10-192.168.36.20', ranges: [{ low: '192.168.36.10', high: '192.168.36.20' }] }));
	expect(await screen.findByRole('heading', { name: '192.168.36.10-192.168.36.20' })).toBeVisible();
	await waitFor(() => expect(screen.getByLabelText('Low')).toHaveValue('192.168.36.10'));
});
