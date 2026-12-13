import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', async () => await import('../../../../lib/testing-page.svelte'));
import { page as pg } from '../../../../lib/testing-page.svelte';
import New from './+page.svelte';

const C = 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const S = 'subclass=01a2421f-1f6d-7173-ac8f-e711a9bf8350';
let calls: { method: string; path: string; body: unknown }[] = [];
beforeEach(() => {
	calls = [];
	goto.mockReset();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		const text = await req.clone().text();
		calls.push({ method: req.method, path, body: text ? JSON.parse(text) : undefined });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === '/v1/ids') return Response.json({ id: S });
		if (path === `/v1/classes/${C}`) return Response.json({ id: C, name: 'phones', keyword: 'class' });
		if (req.method === 'POST' && path === '/v1/subclasses') return Response.json({ id: S, class: C, data: '"acme"' }, { status: 201 });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());

it('with ?class= create posts class and data, then opens the subclass', async () => {
	pg.params = {};
	pg.url = new URL(`http://x/config/subclasses/new?class=${C}`);
	render(New);
	await fireEvent.input(await screen.findByLabelText('Data'), { target: { value: '"acme"' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/config/subclasses/${S}/general`));
	expect(calls.find((c) => c.method === 'POST' && c.path === '/v1/subclasses')!.body).toEqual({ class: C, data: '"acme"' });
});

it('without ?class= the problem shows and there is no form', async () => {
	pg.params = {};
	pg.url = new URL('http://x/config/subclasses/new');
	render(New);
	expect(await screen.findByText('Open a class and use New subclass')).toBeVisible();
	expect(screen.queryByLabelText('Data')).toBeNull();
});
