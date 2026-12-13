import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { batch } from '../stores/batch';
import Harness from './NewEntityHarness.svelte';

const ID = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
let posted: { path: string; body: unknown; ifMatch: string | null }[] = [];
let idStatus = 200;
beforeEach(() => {
	posted = [];
	goto.mockReset();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === '/v1/ids') return idStatus === 200 ? Response.json({ id: ID }) : Response.json({ status: 500, title: 'no ids today' }, { status: 500, headers: { 'Content-Type': 'application/problem+json' } });
		if (req.method === 'POST') {
			posted.push({ path, body: await req.json(), ifMatch: req.headers.get('If-Match') });
			return Response.json({ id: ID });
		}
		return new Response(null, { status: 500 });
	});
});
afterEach(() => {
	vi.unstubAllGlobals();
	idStatus = 200;
});

it('create posts with the draft ETag and opens the new entity', async () => {
	render(Harness);
	const b = await screen.findByRole('button', { name: 'Create' });
	await vi.waitFor(() => expect(b).toBeEnabled());
	await fireEvent.click(b);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/config/groups/${ID}/general`));
	expect(posted).toEqual([{ path: '/v1/groups', body: { name: 'g' }, ifMatch: '"d1"' }]);
});

it('a failed id request shows a problem and keeps the form off', async () => {
	idStatus = 500;
	render(Harness);
	expect(await screen.findByText('no ids today')).toBeVisible();
	expect(screen.getByRole('button', { name: 'Create' })).toBeDisabled();
});

it('Add to batch queues a POST carrying the id', async () => {
	batch.set([]);
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (path === '/v1/ids') return Response.json({ id: ID });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({ effects: [], warnings: [], findings: [], errors: [] });
	});
	render(Harness);
	const b = await screen.findByRole('button', { name: /Add to batch/ });
	await vi.waitFor(() => expect(b).toBeEnabled());
	await fireEvent.click(b);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/config/groups/${ID}/general`));
	let ops: unknown[] = [];
	batch.subscribe((v) => (ops = v))();
	expect(ops).toEqual([{ form: '/config/groups/new', method: 'POST', path: '/v1/groups', body: { name: 'g', id: ID } }]);
	batch.set([]);
});
