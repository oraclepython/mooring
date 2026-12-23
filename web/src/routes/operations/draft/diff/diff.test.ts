import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import Page from './+page.svelte';

it('renders + and - lines with add/remove classes; Discard needs the confirmation', async () => {
	const calls: { method: string; path: string; ifMatch: string | null }[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, ifMatch: req.headers.get('If-Match') });
		if (u.pathname === '/v1/draft/diff')
			return Response.json({ text: '@@ -1 +1 @@\n-old line\n+new line\n same', semantic: [{ path: 'subnet/10.0.0.0/24', kind: 'changed', old: 'a', new: 'b' }] });
		if (u.pathname === '/v1/draft' && req.method === 'GET')
			return Response.json(
				{ head: 'h', base: 'b', changes: [{ seq: 1 }, { seq: 2 }], effects: [], warnings: [], pre_existing: [] },
				{ headers: { ETag: '"h1"' } }
			);
		return new Response(null, { status: 204 });
	});
	render(Page);
	const add = await screen.findByText('+new line');
	expect(screen.getByText(/subnet\/10\.0\.0\.0\/24/)).toBeInTheDocument();
	expect(add).toHaveClass('add');
	expect(screen.getByText('-old line')).toHaveClass('remove');

	await fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
	expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
	expect(await screen.findByText('Discard all 2 draft changes?')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
	const del = calls.find((c) => c.method === 'DELETE')!;
	expect(del.path).toBe('/v1/draft');
	expect(del.ifMatch).toBe('"h1"');
});

function stubDiff(etag: string | null, del: () => Response) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '+a', semantic: [] });
		if (u.pathname === '/v1/draft' && req.method === 'GET')
			return Response.json({ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [], pre_existing: [] }, { headers: etag ? { ETag: etag } : {} });
		if (u.pathname === '/v1/draft' && req.method === 'DELETE') return del();
		return new Response(null, { status: 500 });
	});
}
async function confirmDiscard() {
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Discard' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
}

it('Discard with no readable ETag shows a problem and sends no DELETE', async () => {
	let deletes = 0;
	stubDiff(null, () => {
		deletes++;
		return new Response(null, { status: 204 });
	});
	render(Page);
	await confirmDiscard();
	expect(await screen.findByText(/ETag could not be read/)).toBeInTheDocument();
	expect(deletes).toBe(0);
});

it('Discard with a thrown fetch shows a problem', async () => {
	stubDiff('"h1"', () => {
		throw new TypeError('network');
	});
	render(Page);
	await confirmDiscard();
	expect(await screen.findByText(/No answer from the API/)).toBeInTheDocument();
});

it('a successful discard re-reads GET /v1/drift', async () => {
	let drifts = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/drift') {
			drifts++;
			return Response.json({ current: null });
		}
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '+a', semantic: [] });
		if (u.pathname === '/v1/draft' && req.method === 'GET')
			return Response.json({ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h1"' } });
		if (u.pathname === '/v1/draft' && req.method === 'DELETE') return new Response(null, { status: 204 });
		return new Response(null, { status: 500 });
	});
	render(Page);
	await confirmDiscard();
	await vi.waitFor(() => expect(drifts).toBe(1));
});

import { draft } from '../../../../lib/stores/draft';

it('follows a draft that moves elsewhere', async () => {
	let text = '+one';
	let head = 'h1';
	vi.stubGlobal('fetch', async (req: Request) => (req.url.endsWith('/v1/draft/diff') ? Response.json({ text, semantic: [] }) : Response.json({ head, base: 'b', changes: [{}], warnings: [] })));
	render(Page);
	expect(await screen.findByText('+one')).toBeInTheDocument();
	text = '+two';
	head = 'h2';
	draft.set({ changes: 1, warnings: 0, key: 'b/h2' });
	expect(await screen.findByText('+two')).toBeInTheDocument();
});
