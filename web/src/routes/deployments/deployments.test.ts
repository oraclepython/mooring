import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', () => ({ page: { params: { id: 'd1' }, url: new URL('http://x/deployments/d1') } }));
import List from './+page.svelte';
import Detail from './[id]/+page.svelte';

const dep = { id: 'd1', revision_id: 'r1', status: 'applied', rendered_sha256: 'x', backup: 'bak-1', problems: [], started: '2026-12-03T10:00:00Z' };

it('list renders rows', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ deployments: [dep, { ...dep, id: 'd2', status: 'failed', backup: undefined }] }));
	render(List);
	expect(await screen.findByText('bak-1')).toBeInTheDocument();
	expect(screen.getByText('failed')).toBeInTheDocument();
	expect(screen.getAllByRole('row')).toHaveLength(3);
});

it('Restore sends the POST only after confirming', async () => {
	const posts: (string | null)[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
		if (u.pathname === '/v1/deployments/d1/restore') {
			posts.push(req.headers.get('If-Match'));
			return Response.json({ ...dep, id: 'd3', backup: 'bak-3' }, { status: 201 });
		}
		if (u.pathname === '/v1/deployments/d1') return Response.json(dep);
		if (u.pathname === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h9"' } });
		return new Response(null, { status: 500 });
	});
	render(Detail);
	await fireEvent.click(await screen.findByRole('button', { name: 'Restore' }));
	expect(posts).toEqual([]);
	await fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
	expect(await screen.findByText('Applied')).toBeInTheDocument();
	expect(posts).toEqual(['"h9"']);
});
