import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../../lib/testing-page.svelte';
import Page from './+page.svelte';
import { clear, queue } from '../../../../../lib/stores/batch';

const C = 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const S = 'subclass=01a2421f-1f6d-7173-ac8f-e711a9bf8350';
const klass = { id: C, name: 'phones', keyword: 'vendor-class', options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }], statements: [], comments: [], other: [], subclasses: [{ id: S, data: '"acme"' }] };
let calls: { method: string; path: string; body: unknown }[] = [];
beforeEach(() => {
	calls = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		const text = await req.clone().text();
		calls.push({ method: req.method, path, body: text ? JSON.parse(text) : undefined });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/classes/${C}`) return Response.json(klass, { headers: { ETag: '"d2"' } });
		if (path === '/v1/classes') return Response.json({ classes: [] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: C, tab };
	pg.url = new URL(`http://x/config/classes/${C}/${tab}`);
};

it('General shows the name and keyword; a rename sends PATCH with name only', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'phones' })).toBeVisible();
	expect(screen.getByText('vendor-class')).toBeVisible();
	await fireEvent.input(await screen.findByDisplayValue('phones'), { target: { value: 'handsets' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe(`/v1/classes/${C}`);
	expect(p.body).toEqual({ name: 'handsets' });
});

it('Subclasses lists data linked by id and offers New subclass', async () => {
	at('subclasses');
	render(Page);
	expect(await screen.findByRole('link', { name: '"acme"' })).toHaveAttribute('href', `/config/subclasses/${S}/general`);
	expect(screen.getByRole('link', { name: 'New subclass' })).toHaveAttribute('href', `/config/subclasses/new?class=${C}`);
});

it('Options shows the option editor', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
});

it('a class that exists only in the batch shows the note and its name, and cannot be applied alone', async () => {
	clear();
	queue({ method: 'POST', path: '/v1/classes', body: { id: C, name: 'tablets', keyword: 'vendor-class' }, form: '/config/classes/new' });
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'POST' && path === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } });
	});
	at('general');
	render(Page);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: 'tablets' })).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
	clear();
});

it('Subclasses are paged', async () => {
	const subclasses = Array.from({ length: 30 }, (_, i) => ({ id: `${S}${i}`, data: `"s${i}"` }));
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({ ...klass, subclasses });
	});
	at('subclasses');
	render(Page);
	expect(await screen.findByText('1–25 of 30')).toBeInTheDocument();
	expect(screen.queryByRole('link', { name: '"s25"' })).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(screen.getByRole('link', { name: '"s25"' })).toBeVisible();
});
