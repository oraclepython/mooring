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
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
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

function stubRestore(post: () => Response, draftOk = true) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/deployments/d1/restore') return post();
		if (u.pathname === '/v1/deployments/d1') return Response.json(dep);
		if (u.pathname === '/v1/draft') {
			if (!draftOk) throw new TypeError('network');
			return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h9"' } });
		}
		return new Response(null, { status: 500 });
	});
}
async function restoreNow() {
	await fireEvent.click(await screen.findByRole('button', { name: 'Restore' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
}

it('a lost restore answer is reported and Restore stays locked', async () => {
	stubRestore(() => {
		throw new TypeError('network');
	});
	render(Detail);
	await restoreNow();
	expect(await screen.findByText(/may or may not have run/)).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Restore' })).toBeDisabled();
});

it('a failed ETag read is a normal problem, not a lost answer', async () => {
	stubRestore(() => new Response(null, { status: 500 }), false);
	render(Detail);
	await restoreNow();
	expect(await screen.findByText(/ETag could not be read/)).toBeInTheDocument();
	expect(screen.queryByText(/may or may not have run/)).toBeNull();
});

it('after a 412 a Back button clears the failure and re-enables Restore', async () => {
	stubRestore(() => Response.json({ status: 412, title: 'precondition failed' }, { status: 412, headers: { 'Content-Type': 'application/problem+json' } }));
	render(Detail);
	await restoreNow();
	await fireEvent.click(await screen.findByRole('button', { name: 'Back' }));
	expect(screen.queryByText('precondition failed')).toBeNull();
	expect(screen.getByRole('button', { name: 'Restore' })).toBeEnabled();
});
