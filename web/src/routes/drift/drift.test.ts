import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import Page from './+page.svelte';

const base = { rendered_equal: true, semantic_diff: [], live_sha256: 'aaa111', deployed_sha256: 'bbb222' };

it('no drift shows "No drift" and no Reconcile', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ ...base, drift: false }));
	render(Page);
	expect(await screen.findByText('No drift')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Reconcile' })).toBeNull();
});

it('drift shows the diff and both hashes; Reconcile needs the confirmation', async () => {
	const posts: (string | null)[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
		if (u.pathname === '/v1/drift')
			return Response.json({ ...base, drift: true, rendered_equal: false, semantic_diff: [{ subject: 'subnet 10.0.0.0/24', change: 'changed' }] });
		if (u.pathname === '/v1/reconcile') {
			posts.push(req.headers.get('If-Match'));
			return Response.json({ changed: true, head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] });
		}
		if (u.pathname === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h2"' } });
		return new Response(null, { status: 500 });
	});
	render(Page);
	expect(await screen.findByText(/subnet 10\.0\.0\.0\/24/)).toBeInTheDocument();
	expect(screen.getByText(/aaa111/)).toBeInTheDocument();
	expect(screen.getByText(/bbb222/)).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Reconcile' }));
	expect(posts).toEqual([]);
	await fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
	await vi.waitFor(() => expect(posts).toEqual(['"h2"']));
});
