import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import Page from './+page.svelte';
import { clear, queue } from '../../../../../lib/stores/batch';

const C = 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const S = 'subclass=01a2421f-1f6d-7173-ac8f-e711a9bf8350';
const sub = { id: S, class: C, class_name: 'phones', data: '"acme"', options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }], statements: [], comments: [], other: [] };
beforeEach(() => {
	goto.mockReset();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/subclasses/${S}`) return req.method === 'DELETE' ? Response.json({}) : Response.json(sub, { headers: { ETag: '"d2"' } });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: S, tab };
	pg.url = new URL(`http://x/config/subclasses/${S}/${tab}`);
};

it('shows the data as title and the class in the crumb as a link', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: '"acme"' })).toBeVisible();
	expect(screen.getAllByRole('link', { name: 'phones' })[0]).toHaveAttribute('href', `/config/classes/${C}/general`);
});

it('the class is linked once on the page', async () => {
	at('general');
	render(Page);
	await screen.findByRole('heading', { name: '"acme"' });
	expect(screen.getAllByRole('link', { name: 'phones' })).toHaveLength(1);
});

it('Options shows the option editor', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
});

it('Delete goes to the class Subclasses tab', async () => {
	at('general');
	render(Page);
	await screen.findByRole('heading', { name: '"acme"' });
	await fireEvent.click(screen.getByRole('button', { name: 'Delete…' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/config/classes/${C}/subclasses`));
});

it('a subclass that exists only in the batch shows the note and its name, and cannot be applied alone', async () => {
	clear();
	queue({ method: 'POST', path: '/v1/subclasses', body: { id: S, class: C, data: '"zed"' }, form: '/config/subclasses/new' });
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'POST' && path === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } });
	});
	at('general');
	render(Page);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: '"zed"' })).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
	clear();
});
