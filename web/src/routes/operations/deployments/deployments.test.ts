import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import List from './+page.svelte';
import Detail from './[id]/+page.svelte';
import { fmtTime } from '../../../lib/time';

const dep = { id: 'd1', revision_id: 'r1', status: 'applied', rendered_sha256: 'x', backup: 'bak-1', problems: [], started: '2026-12-03T10:00:00Z' };

beforeEach(() => {
	pg.params = { id: 'd1' };
	pg.url = new URL('http://x/operations/deployments');
	vi.mocked(goto).mockClear();
});

/** stubList answers GET /v1/deployments and returns the query strings asked. */
function stubList(deployments: unknown[], total = deployments.length) {
	const asked: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname !== '/v1/deployments') return new Response(null, { status: 500 });
		asked.push(u.search);
		return Response.json({ deployments, page: { total, offset: Number(u.searchParams.get('offset')), limit: Number(u.searchParams.get('limit')) } });
	});
	return asked;
}

it('the page shows the preserved copies above the list', async () => {
	stubList([dep]);
	render(List);
	expect(screen.getByRole('heading', { level: 2, name: 'Preserved' })).toBeInTheDocument();
});
it('list renders rows', async () => {
	stubList([dep, { ...dep, id: 'd2', status: 'failed', backup: undefined }]);
	render(List);
	expect(await screen.findByText('bak-1')).toBeInTheDocument();
	expect(screen.getByText('failed')).toBeInTheDocument();
	expect(screen.getAllByRole('row')).toHaveLength(3);
});
it('a row links to its deployment, with its time formatted and record-only marked', async () => {
	stubList([{ ...dep, record_only: true }]);
	render(List);
	expect(await screen.findByText('applied (record only)')).toBeInTheDocument();
	expect(screen.getByRole('link', { name: fmtTime(dep.started, null) })).toHaveAttribute('href', '/operations/deployments/d1');
});
it('asks for the first page of 25', async () => {
	const asked = stubList([dep]);
	render(List);
	await screen.findByText('bak-1');
	expect(asked).toEqual(['?limit=25&offset=0']);
});
it('asks for the window the URL names', async () => {
	pg.url = new URL('http://x/operations/deployments?offset=25&limit=25');
	const asked = stubList([dep], 40);
	render(List);
	await screen.findByText('bak-1');
	expect(asked).toEqual(['?limit=25&offset=25']);
	expect(goto).not.toHaveBeenCalled();
});
it('goes to the last page when the offset is past the total', async () => {
	pg.url = new URL('http://x/operations/deployments?offset=100');
	stubList([], 30);
	render(List);
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/operations/deployments?offset=25', { reset: false }));
});

it('the deployment page shows its times in the one format', async () => {
	vi.stubGlobal('fetch', async (req: Request) =>
		new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname === '/v1/deployments/d1'
			? Response.json({ ...dep, finished: '2026-12-03T10:00:09Z' })
			: new Response(null, { status: 500 }));
	render(Detail);
	expect(await screen.findByText(fmtTime(dep.started, null))).toBeInTheDocument();
	expect(screen.getByText(fmtTime('2026-12-03T10:00:09Z', null))).toBeInTheDocument();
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

it('the list is read again after a preserved copy is restored', async () => {
	let reads = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft') return Response.json({}, { headers: { ETag: '"h9"' } });
		if (u.pathname === '/v1/preserved/p1/restore') return Response.json({ ...dep, id: 'd3' }, { status: 201 });
		if (u.pathname === '/v1/preserved')
			return Response.json({ preserved: [{ id: 'p1', created: dep.started, note: 'n', revision_id: 'r1', rendered_sha256: 'x', size: 1, leases_absent: false, intact: true, current: false }], page: { total: 1, offset: 0, limit: 10 } });
		if (u.pathname === '/v1/deployments') {
			reads++;
			return Response.json({ deployments: [dep], page: { total: 1, offset: 0, limit: 25 } });
		}
		return new Response(null, { status: 500 });
	});
	render(List);
	await screen.findByText('bak-1');
	await fireEvent.click(await screen.findByRole('button', { name: 'Restore' }));
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Restore' }));
	await vi.waitFor(() => expect(reads).toBe(2));
});

it('the page has Clean up now below the preserved copies, and reads the list again after it', async () => {
	let reads = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/deployments/retention') return Response.json({ would_remove: 1, oldest: dep.started, days: 90, keep: 10, max_months: 12 });
		if (u.pathname === '/v1/deployments/cleanup') return Response.json({ removed: 1, failed: [] });
		if (u.pathname === '/v1/deployments') {
			reads++;
			return Response.json({ deployments: [dep], page: { total: 1, offset: 0, limit: 25 } });
		}
		return new Response(null, { status: 500 });
	});
	render(List);
	await screen.findByText('bak-1');
	const button = screen.getByRole('button', { name: 'Clean up now' });
	expect(screen.getByRole('heading', { name: 'Preserved' }).compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	await fireEvent.click(button);
	await fireEvent.click(await screen.findByRole('button', { name: 'Clean up' }));
	await vi.waitFor(() => expect(reads).toBe(2));
});

const problemAnswer = (status: number, title: string) => () => Response.json({ status, title }, { status, headers: { 'Content-Type': 'application/problem+json' } });
function stubDetail(answer: () => Response) {
	vi.stubGlobal('fetch', async () => answer());
}

it('a removed deployment says so, with a link to all, no error box and no Restore', async () => {
	stubDetail(problemAnswer(404, 'NOT-FOUND-TITLE'));
	render(Detail);
	expect(await screen.findByText('Removed by retention, or never existed.')).toBeInTheDocument();
	expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Deployment d1');
	expect(screen.getByRole('link', { name: 'All deployments' })).toHaveAttribute('href', '/operations/deployments');
	expect(screen.queryByText('NOT-FOUND-TITLE')).toBeNull();
	expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull();
});

it('another problem on the deployment page is shown as a problem', async () => {
	stubDetail(problemAnswer(500, 'STORE-FAILED'));
	render(Detail);
	expect(await screen.findByText('STORE-FAILED')).toBeInTheDocument();
	expect(screen.queryByText('Removed by retention, or never existed.')).toBeNull();
});
