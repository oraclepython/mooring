import { render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import Page from './+page.svelte';
import { clear, queue } from '../../../../../lib/stores/batch';

const S = 'shared-network=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
const N1 = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const sn = {
	id: S, name: 'office', parent: 'global', subnets: ['10.5.0.0_24'],
	options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }], statements: [], comments: [], other: []
};
beforeEach(() => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/shared-networks/${S}`) return Response.json(sn);
		if (path === `/v1/shared-networks/${S}/subnets`) return Response.json({ subnets: [{ id: N1, network: '10.5.0.0/24' }], page: { total: 1, offset: 0, limit: 50 } });
		if (path === '/v1/classes') return Response.json({ classes: [] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: S, tab };
	pg.url = new URL(`http://x/network/shared-networks/${S}/${tab}`);
};

it('General shows the name and parent', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'office' })).toBeVisible();
	expect(await screen.findByDisplayValue('global')).toBeVisible();
});

it('Subnets lists the subnets as links by id', async () => {
	at('subnets');
	render(Page);
	expect(await screen.findByRole('link', { name: '10.5.0.0/24' })).toHaveAttribute('href', `/network/subnets/${N1}/general`);
});

it('Options shows the option editor', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
});

it('a shared network that exists only in the batch shows the note and its name, and cannot be applied alone', async () => {
	clear();
	queue({ method: 'POST', path: '/v1/shared-networks', body: { id: S, name: 'lab' }, form: '/network/shared-networks/new' });
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'POST' && path === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } });
	});
	at('general');
	render(Page);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: 'lab' })).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
	clear();
});
