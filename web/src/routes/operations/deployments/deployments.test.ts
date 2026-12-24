import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
import { tick } from 'svelte';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import List from './+page.svelte';
import Detail from './[id]/[tab]/+page.svelte';
import DeploymentPage from '../../../lib/components/DeploymentPage.svelte';
import { load as bare } from './[id]/+page';
import { load as tabbed } from './[id]/[tab]/+page';
import { fmtTime } from '../../../lib/time';

const dep = { id: 'd1', revision_id: 'r1', status: 'applied', rendered_sha256: 'x', backup: 'bak-1', problems: [], started: '2026-12-03T10:00:00Z' };

beforeEach(() => {
	pg.params = { id: 'd1', tab: 'details' };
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
	expect(screen.getByRole('link', { name: fmtTime(dep.started, null) })).toHaveAttribute('href', '/operations/deployments/d1/details');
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

it('a row carries the list it was opened from', async () => {
	pg.url = new URL('http://x/operations/deployments?q=applied&offset=50&limit=50');
	stubList([dep], 120);
	render(List);
	expect(await screen.findByRole('link', { name: fmtTime(dep.started, null) })).toHaveAttribute(
		'href',
		'/operations/deployments/d1/details?from=' + encodeURIComponent('q=applied&offset=50&limit=50')
	);
});

/** redirected returns [status, location] of a load that redirects, or null. */
function redirected(run: () => unknown) {
	try {
		run();
	} catch (e) {
		const r = e as { status: number; location: string };
		return [r.status, r.location];
	}
	return null;
}
it('no tab and an unknown tab go to details, the search kept', () => {
	const url = new URL('http://x/operations/deployments/d1?from=offset%3D25');
	const to = [307, '/operations/deployments/d1/details?from=offset%3D25'];
	expect(redirected(() => bare({ params: { id: 'd1' }, url }))).toEqual(to);
	expect(redirected(() => tabbed({ params: { id: 'd1', tab: 'nope' }, url }))).toEqual(to);
	for (const tab of ['details', 'changes', 'file']) expect(redirected(() => tabbed({ params: { id: 'd1', tab }, url }))).toBeNull();
});

/** stubOne answers each deployment read with dep, its id and the extra fields. */
function stubOne(extra: Record<string, unknown> = {}) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const m = /\/v1\/deployments\/([^/]+)$/.exec(new URL(req.url).pathname);
		return m ? Response.json({ ...dep, id: m[1], ...extra }) : new Response(null, { status: 500 });
	});
}
const h1 = () => screen.getByRole('heading', { level: 1 });
const path = () => screen.getByRole('navigation', { name: 'Path' });
const tabTo = async (tab: string) => {
	pg.params = { ...pg.params, tab };
	await tick();
};

it('the path leads back to the page of the list it came from', async () => {
	pg.url = new URL('http://x/operations/deployments/d1/details?from=' + encodeURIComponent('q=applied&offset=50&limit=50'));
	stubOne();
	render(Detail);
	expect(path()).toHaveTextContent('Deployments › d1');
	await vi.waitFor(() => expect(path()).toHaveTextContent('Deployments › ' + fmtTime(dep.started, null)));
	expect(within(path()).getByRole('link', { name: 'Deployments' })).toHaveAttribute('href', '/operations/deployments?q=applied&offset=50&limit=50');
	expect(h1()).toHaveTextContent('Deployment of ' + fmtTime(dep.started, null));
});
it('the path without from leads to the plain list', async () => {
	stubOne();
	render(Detail);
	expect(within(path()).getByRole('link', { name: 'Deployments' })).toHaveAttribute('href', '/operations/deployments');
});

it('older and newer keep the tab and the query', async () => {
	pg.params = { id: 'd1', tab: 'file' };
	pg.url = new URL('http://x/operations/deployments/d1/file?from=offset%3D25&x=1');
	stubOne({ older: 'd0', newer: 'd2' });
	render(Detail);
	expect(await screen.findByRole('link', { name: '‹ older' })).toHaveAttribute('href', '/operations/deployments/d0/file?from=offset%3D25&x=1');
	expect(screen.getByRole('link', { name: 'newer ›' })).toHaveAttribute('href', '/operations/deployments/d2/file?from=offset%3D25&x=1');
});
it('at the ends older and newer are text, not links', async () => {
	stubOne();
	render(Detail);
	await screen.findByRole('button', { name: 'Restore' });
	for (const t of ['‹ older', 'newer ›']) {
		expect(screen.getByText(t)).toHaveAttribute('aria-disabled', 'true');
		expect(screen.queryByRole('link', { name: t })).toBeNull();
	}
});

it.each([
	['applied', 'ok', ''],
	['running', 'info', 'It is still running.'],
	['interrupted', 'warn', 'Only an applied deployment can be restored.'],
	['restored', 'warn', 'Only an applied deployment can be restored.'],
	['failed', 'error', 'Only an applied deployment can be restored.'],
	['restore_failed', 'error', 'Only an applied deployment can be restored.']
])('status %s: chip %s, Restore and its reason', async (status, tone, reason) => {
	stubOne({ status, record_only: true });
	render(Detail);
	const button = await screen.findByRole('button', { name: 'Restore' });
	expect(screen.getByText(`${status} (record only)`, { selector: '.chip' })).toHaveClass(tone);
	if (reason) {
		expect(button).toBeDisabled();
		expect(button).toHaveAccessibleDescription(reason);
		expect(screen.getByText(reason)).toBeVisible();
	} else {
		expect(button).toBeEnabled();
		expect(button).not.toHaveAttribute('aria-describedby');
	}
});

it('Restore is on all three tabs, the id and list on details only', async () => {
	stubOne();
	render(Detail);
	await screen.findByRole('button', { name: 'Restore' });
	expect(screen.getByText('d1', { selector: 'dd code' })).toBeInTheDocument();
	for (const tab of ['changes', 'file']) {
		await tabTo(tab);
		expect(screen.getByRole('button', { name: 'Restore' })).toBeEnabled();
		expect(screen.getByText('…')).toBeInTheDocument();
		expect(screen.queryByText('bak-1')).toBeNull();
		const name = tab === 'changes' ? 'Changes' : 'File';
		expect(screen.getByRole('link', { name })).toHaveAttribute('aria-current', 'page');
	}
});

it('a restore result survives a tab change, not another deployment', async () => {
	stubRestore(() => Response.json({ ...dep, id: 'd3' }, { status: 201 }));
	render(Detail);
	await restoreNow();
	await screen.findByText('Applied');
	await tabTo('file');
	expect(screen.getByText('Applied')).toBeInTheDocument();
	pg.params = { id: 'd2', tab: 'file' };
	await tick();
	expect(screen.queryByText('Applied')).toBeNull();
});
it('a lost answer survives a tab change, not another deployment', async () => {
	let lose = true;
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url).pathname;
		if (p.endsWith('/restore') && lose) throw new TypeError('network');
		if (p.endsWith('/v1/draft')) return Response.json({}, { headers: { ETag: '"h9"' } });
		return Response.json({ ...dep, id: p.split('/').pop() });
	});
	render(Detail);
	await restoreNow();
	await screen.findByText(/may or may not have run/);
	lose = false;
	await tabTo('changes');
	expect(screen.getByText(/may or may not have run/)).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Restore' })).toBeDisabled();
	pg.params = { id: 'd2', tab: 'changes' };
	await tick();
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Restore' })).toBeEnabled());
	expect(screen.queryByText(/may or may not have run/)).toBeNull();
});
it('a confirmed restore goes to the deployment it was confirmed on', async () => {
	const posts: string[] = [];
	let draft = (_: Response) => {};
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url).pathname;
		if (p.endsWith('/restore')) {
			posts.push(p.split('/').slice(-2)[0]);
			return Response.json({ ...dep, id: 'd3' }, { status: 201 });
		}
		if (p.endsWith('/v1/draft')) return new Promise<Response>((r) => (draft = r));
		return Response.json({ ...dep, id: p.split('/').pop() });
	});
	render(Detail);
	await restoreNow();
	pg.params = { id: 'd2', tab: 'details' };
	await tick();
	draft(Response.json({}, { headers: { ETag: '"h9"' } }));
	await vi.waitFor(() => expect(posts).toEqual(['d1']));
});

it('a removed deployment has no tabs, older or newer, and leads back to its page of the list', async () => {
	pg.url = new URL('http://x/operations/deployments/d1/details?from=offset%3D25');
	stubDetail(problemAnswer(404, 'gone'));
	render(Detail);
	await screen.findByText('Removed by retention, or never existed.');
	expect(screen.getByRole('link', { name: 'All deployments' })).toHaveAttribute('href', '/operations/deployments?offset=25');
	expect(screen.queryByRole('navigation', { name: 'Tabs' })).toBeNull();
	expect(screen.queryByText('‹ older')).toBeNull();
	expect(screen.queryByText('newer ›')).toBeNull();
});

/** stubSlow holds the read of d1 back; release answers it. */
function stubSlow() {
	let release = () => {};
	const read = vi.fn();
	vi.stubGlobal('fetch', async (req: Request) => {
		const id = new URL(req.url).pathname.split('/').pop();
		if (id === 'd1') await new Promise<void>((r) => (release = r));
		read(id);
		return Response.json({ ...dep, id, backup: 'bak-of-' + id });
	});
	return {
		read,
		release: async () => {
			release();
			await vi.waitFor(() => expect(read).toHaveBeenCalledWith('d1'));
			await new Promise((r) => setTimeout(r, 20));
		}
	};
}
it('on the page, a slow older answer is dropped', async () => {
	const s = stubSlow();
	render(Detail);
	pg.params = { id: 'd2', tab: 'details' };
	await screen.findByText('bak-of-d2');
	await s.release();
	expect(screen.getByText('bak-of-d2')).toBeInTheDocument();
});
it('in the component, a slow older answer is dropped', async () => {
	const s = stubSlow();
	const { rerender } = render(DeploymentPage, { id: 'd1', tab: 'details' });
	await rerender({ id: 'd2', tab: 'details' });
	await screen.findByText('bak-of-d2');
	await s.release();
	expect(screen.getByText('bak-of-d2')).toBeInTheDocument();
});
