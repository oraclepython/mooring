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
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/operations/deployments?offset=25', { reset: false, replaceState: true }));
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
	pg.url = new URL('http://x/operations/deployments/d1/file?from=offset%3D25&x=1&against=live&show=nope');
	stubOne({ older: 'd0', newer: 'd2' });
	render(Detail);
	expect(await screen.findByRole('link', { name: '‹ older' })).toHaveAttribute('href', '/operations/deployments/d0/file?from=offset%3D25&against=live');
	expect(screen.getByRole('link', { name: 'newer ›' })).toHaveAttribute('href', '/operations/deployments/d2/file?from=offset%3D25&against=live');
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
		if (p.endsWith('/file') || p.endsWith('/diff')) return new Response(null, { status: 500 });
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
it('older and newer are no links while a restore runs or its answer is lost', async () => {
	let answer = (_: Response) => {};
	let fail = (_: Error) => {};
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url).pathname;
		if (p.endsWith('/restore')) return new Promise<Response>((r, f) => ((answer = r), (fail = f)));
		if (p.endsWith('/v1/draft')) return Response.json({}, { headers: { ETag: '"h9"' } });
		return Response.json({ ...dep, id: p.split('/').pop(), older: 'd0', newer: 'd2' });
	});
	render(Detail);
	await screen.findByRole('link', { name: '‹ older' });
	const links = () => ['‹ older', 'newer ›'].filter((name) => screen.queryByRole('link', { name })).length;
	await restoreNow();
	await vi.waitFor(() => expect(links()).toBe(0));
	await new Promise((r) => setTimeout(r, 20)); // the POST is sent after the draft's ETag is read
	answer(Response.json({ ...dep, id: 'd3' }, { status: 201 }));
	await vi.waitFor(() => expect(links()).toBe(2));
	await restoreNow();
	await vi.waitFor(() => expect(links()).toBe(0));
	await new Promise((r) => setTimeout(r, 20));
	fail(new TypeError('network'));
	await screen.findByText(/may or may not have run/);
	expect(links()).toBe(0);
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

type Sent = { path: string; against: string | null };
const diffBody = {
	against: 'before',
	lines: [
		...Array.from({ length: 8 }, (_, i) => ({ op: ' ', old: i + 1, new: i + 1, text: 'same' + i + ';' })),
		{ op: '+', new: 9, text: 'option domain-name "new";' },
		{ op: '-', old: 9, text: 'option domain-name "old";' }
	],
	added: 1,
	removed: 1,
	secret_changed: false,
	exact: true
};
const fileBody = { text: 'one;\ntwo;\n', exact: true };

/** stubViewer answers the deployment, its file and its difference, and records the reads of the last two. */
function stubViewer(o: { dep?: object; file?: () => Response | Promise<Response>; diff?: (against: string, id: string) => Response | Promise<Response> } = {}) {
	const sent: Sent[] = [];
	const reads = { dep: 0 };
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url);
		const [, id, sub] = /\/v1\/deployments\/([^/]+)(?:\/(\w+))?$/.exec(u.pathname) ?? [];
		if (u.pathname.endsWith('/v1/draft')) return Response.json({}, { headers: { ETag: '"h9"' } });
		if (sub === 'restore') return Response.json({ ...dep, id: 'd3' }, { status: 201 });
		if (sub === 'file' || sub === 'diff') {
			const against = u.searchParams.get('against');
			sent.push({ path: id + '/' + sub, against });
			if (sub === 'file') return o.file ? o.file() : Response.json(fileBody);
			return o.diff ? o.diff(against ?? '', id) : Response.json({ ...diffBody, against });
		}
		if (!id) return new Response(null, { status: 500 });
		reads.dep++;
		return Response.json({ ...dep, id, ...o.dep });
	});
	return { sent, reads };
}
/** open shows a tab of d1 with the query q; goto moves the address as the app's would. */
function open(tab: string, q = '') {
	pg.params = { id: 'd1', tab };
	pg.url = new URL(`http://x/operations/deployments/d1/${tab}${q}`);
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(to as string, pg.url);
	});
	return render(Detail);
}
const region = () => screen.findByRole('region');
const radio = (name: string) => screen.getByRole('radio', { name });
const refusal = (status: number, code: string, message: string) => () =>
	Response.json({ status, title: 'Refused', errors: [{ code, message }] }, { status, headers: { 'Content-Type': 'application/problem+json' } });
const NOT_EXACT = 'Written again from the stored configuration; the layout can differ from the file installed then.';
const NOT_APPLIED = 'This deployment was not applied: this is the file it would have installed.';
const SECRET = "A key's secret differs; it is not shown.";
const BEFORE = 'From the file just before this deployment to the one it installed.';
const LIVE = 'From dhcpd.conf on the server now to the file of this deployment: green comes back, red goes.';

it('the File tab shows the file with its line numbers, without the last empty line', async () => {
	const s = stubViewer();
	open('file');
	const win = await region();
	expect(win).toHaveAccessibleName('dhcpd.conf of this deployment');
	expect([...win.querySelectorAll('.row')].map((r) => r.textContent?.trim())).toEqual(['1one;', '2two;']);
	expect(s.sent).toEqual([{ path: 'd1/file', against: null }]);
	for (const t of [NOT_EXACT, NOT_APPLIED]) expect(screen.queryByText(t)).toBeNull();
});
it.each(['file', 'changes'])('%s: says when the file is not exact and the deployment not applied', async (tab) => {
	stubViewer({ dep: { status: 'failed' }, file: () => Response.json({ ...fileBody, exact: false }), diff: () => Response.json({ ...diffBody, exact: false }) });
	open(tab);
	await region();
	expect(screen.getByText(NOT_EXACT)).toBeInTheDocument();
	expect(screen.getByText(NOT_APPLIED)).toBeInTheDocument();
});
it.each([
	['running', 'This deployment is still running: this is the file it is installing. Reload the page when it has finished.'],
	['interrupted', 'This deployment was interrupted: this is the file it was installing, which may or may not have become dhcpd.conf.']
])('%s: the note does not say that it was not applied', async (status, text) => {
	stubViewer({ dep: { status } });
	open('file');
	await region();
	expect(screen.getByText(text)).toBeInTheDocument();
	expect(screen.queryByText(NOT_APPLIED)).toBeNull();
});
it('Changes: the counts, the removed line first, only the changes, no secret line', async () => {
	const s = stubViewer();
	open('changes');
	const win = await region();
	expect([...win.querySelectorAll('.sign')].map((e) => e.textContent).join('')).toBe('   -+');
	expect(win).toHaveTextContent('⋯ 5 unchanged lines');
	expect(screen.getByText('1 added, 1 removed')).toBeInTheDocument();
	expect(screen.getByText(BEFORE)).toBeInTheDocument();
	expect(screen.queryByText(SECRET)).toBeNull();
	expect(radio('What this deployment changed')).toBeChecked();
	expect(radio('Only the changes')).toBeChecked();
	expect(s.sent).toEqual([{ path: 'd1/diff', against: 'before' }]);
});
it('Changes says that a secret differs', async () => {
	stubViewer({ diff: () => Response.json({ ...diffBody, secret_changed: true }) });
	open('changes');
	expect(await screen.findByText(SECRET)).toBeInTheDocument();
});
it('no difference: said, with no window for only the changes and one for the whole file', async () => {
	stubViewer({ diff: () => Response.json({ ...diffBody, lines: [{ op: ' ', old: 1, new: 1, text: 'a;' }], added: 0, removed: 0 }) });
	open('changes');
	expect(await screen.findByText('No difference.')).toBeInTheDocument();
	expect(screen.queryByRole('region')).toBeNull();
	await fireEvent.click(radio('Whole file, changes highlighted'));
	expect(await region()).toHaveTextContent('a;');
});
it('the switches go into the address, the rest kept, and Show reads nothing', async () => {
	const s = stubViewer();
	open('changes', '?from=offset%3D25');
	await region();
	const opts = { replace: true, reset: false };
	await fireEvent.click(radio('Whole file, changes highlighted'));
	expect(goto).toHaveBeenLastCalledWith('/operations/deployments/d1/changes?from=offset%3D25&show=all', opts);
	await vi.waitFor(() => expect(screen.getByRole('region')).toHaveTextContent('same0;'));
	await new Promise((r) => setTimeout(r, 20));
	expect(s.sent).toHaveLength(1);
	await fireEvent.click(radio('What restoring it would change'));
	expect(goto).toHaveBeenLastCalledWith('/operations/deployments/d1/changes?from=offset%3D25&show=all&against=live', opts);
	expect(await screen.findByText(LIVE)).toBeInTheDocument();
	expect(screen.queryByText(BEFORE)).toBeNull();
	await vi.waitFor(() => expect(s.sent.at(-1)).toEqual({ path: 'd1/diff', against: 'live' }));
	await fireEvent.click(radio('What this deployment changed'));
	await fireEvent.click(radio('Only the changes'));
	expect(goto).toHaveBeenLastCalledWith('/operations/deployments/d1/changes?from=offset%3D25', opts);
});
it('the address sets the switches', async () => {
	const s = stubViewer();
	open('changes', '?against=live&show=all');
	await region();
	expect(radio('What restoring it would change')).toBeChecked();
	expect(radio('Whole file, changes highlighted')).toBeChecked();
	expect(screen.getByRole('region')).toHaveTextContent('same0;');
	expect(s.sent).toEqual([{ path: 'd1/diff', against: 'live' }]);
});
it('no_backup is plain muted text in place of the window, the switches usable', async () => {
	stubViewer({ diff: (a) => (a === 'live' ? Response.json(diffBody) : refusal(409, 'no_backup', 'There is no backup of it.')()) });
	open('changes');
	expect(await screen.findByText('There is no backup of it.')).toHaveClass('muted');
	expect(screen.queryByRole('alert')).toBeNull();
	expect(screen.queryByRole('region')).toBeNull();
	await fireEvent.click(radio('What restoring it would change'));
	await region();
	expect(screen.queryByText('There is no backup of it.')).toBeNull();
});
it.each(['file', 'changes'])('%s: another refusal is shown as a problem', async (tab) => {
	const no = refusal(409, 'file_unavailable', 'It cannot be shown.');
	stubViewer({ file: no, diff: no });
	open(tab);
	expect(await screen.findByRole('alert')).toHaveTextContent('It cannot be shown.');
	expect(screen.queryByRole('region')).toBeNull();
});
it.each(['file', 'changes'])('%s: a 404 says the deployment is gone', async (tab) => {
	const no = refusal(404, 'not_found', 'NOT-THERE');
	stubViewer({ file: no, diff: no });
	open(tab);
	expect(await screen.findByText('Removed by retention, or never existed.')).toBeInTheDocument();
	expect(screen.queryByText('NOT-THERE')).toBeNull();
});

it.each(['file', 'changes'])('%s: no live file configured is not a removed deployment', async (tab) => {
	const no = refusal(404, 'no_live_file', 'no live file is configured');
	stubViewer({ file: no, diff: no });
	open(tab);
	expect(await screen.findByText(/no live file is configured/)).toBeTruthy();
	expect(screen.queryByText('Removed by retention, or never existed.')).toBeNull();
});
it('a slow answer for the other comparison is dropped', async () => {
	let release = (_: Response) => {};
	stubViewer({
		diff: (a) => (a === 'live' ? Response.json({ ...diffBody, added: 7 }) : new Promise<Response>((r) => (release = r)))
	});
	open('changes');
	await screen.findByRole('radio', { name: 'What restoring it would change' });
	await new Promise((r) => setTimeout(r, 20));
	await fireEvent.click(radio('What restoring it would change'));
	await screen.findByText('7 added, 1 removed');
	release(Response.json(diffBody));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.getByText('7 added, 1 removed')).toBeInTheDocument();
});
it.each(['file', 'changes'])('%s: a slow answer for the previous deployment is dropped', async (tab) => {
	let release = (_: Response) => {};
	const slow = () => new Promise<Response>((r) => (release = r));
	let asked = 0;
	const s = stubViewer({
		file: () => (asked++ ? Response.json({ ...fileBody, text: 'of-d2;' }) : slow()),
		diff: (_, id) => (id === 'd2' ? Response.json({ ...diffBody, added: 7 }) : slow())
	});
	const { default: Tab } =
		tab === 'file' ? await import('../../../lib/components/DeploymentFileTab.svelte') : await import('../../../lib/components/DeploymentChangesTab.svelte');
	pg.url = new URL(`http://x/operations/deployments/d1/${tab}`);
	const { rerender } = render(Tab, { id: 'd1', status: 'applied', after: null });
	await vi.waitFor(() => expect(s.sent).toHaveLength(1));
	await rerender({ id: 'd2', status: 'applied', after: null });
	const shown = () => (tab === 'file' ? screen.getByText('of-d2;') : screen.getByText('7 added, 1 removed'));
	await vi.waitFor(shown);
	release(Response.json(tab === 'file' ? fileBody : diffBody));
	await new Promise((r) => setTimeout(r, 20));
	expect(shown()).toBeInTheDocument();
});
it.each([
	['file', 'd1/file'],
	['changes', 'd1/diff']
])('%s: read again after a restore, and so is the deployment', async (tab, path) => {
	const s = stubViewer();
	open(tab);
	await region();
	expect([s.sent.length, s.reads.dep]).toEqual([1, 1]);
	await restoreNow();
	await screen.findByText('Applied');
	await vi.waitFor(() => expect([s.sent.length, s.reads.dep]).toEqual([2, 2]));
	expect(s.sent.at(-1)?.path).toBe(path);
});
