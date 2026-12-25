import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { page as pg } from '../../../lib/testing-page.svelte';
import { connectDrift } from '../../../lib/stores/drift';
import { fmtTime } from '../../../lib/time';
import List from './+page.svelte';
import Detail from './[id]/+page.svelte';

class FakeES {
	static last: FakeES;
	onopen: (() => void) | null = null;
	onerror: (() => void) | null = null;
	readyState = 1;
	listeners: Record<string, ((e: { data: string }) => void)[]> = {};
	constructor() {
		FakeES.last = this;
	}
	addEventListener(n: string, f: (e: { data: string }) => void) {
		(this.listeners[n] ??= []).push(f);
	}
	close() {}
	emit(n: string, data: unknown = {}) {
		for (const f of this.listeners[n] ?? []) f({ data: JSON.stringify(data) });
	}
}
let close: () => void;
beforeEach(() => {
	pg.params = { id: 'op-1' };
	pg.url = new URL('http://x/operations/activity');
	close = connectDrift(() => new FakeES() as unknown as EventSource);
});
afterEach(() => {
	close();
	vi.unstubAllGlobals();
});

type Call = { method: string; path: string; search: string; body: unknown };
function serve(answer: (c: Call) => Response | Promise<Response>) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, search: u.search, body: text ? JSON.parse(text) : null };
		calls.push(c);
		return answer(c);
	});
	return calls;
}
const created = '2026-12-25T10:00:00Z';
const finished = '2026-12-25T10:01:00Z';
const listed = (operations: unknown[]) => Response.json({ operations, page: { total: operations.length, offset: 0, limit: 25 } });

// ---- the list
it('lists started, what, status in words and ended; a row links to its page', async () => {
	pg.url = new URL('http://x/operations/activity?kind=change-set&status=needs_attention');
	const calls = serve(() =>
		listed([
			{ id: 'op-1', kind: 'change-set', status: 'needs_attention', stage: 'staged', created, title: 'Change set of 2 steps' },
			{ id: 'op-2', kind: 'batch', status: 'done', stage: '', created: finished, finished, title: 'Batch of 1 step' }
		]));
	render(List);
	expect(await screen.findByText('Change set of 2 steps')).toBeInTheDocument();
	expect(calls[0].path).toBe('/v1/operations');
	expect(calls[0].search).toBe('?kind=change-set&status=needs_attention&limit=25&offset=0');
	expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Started', 'What', 'Status', 'Ended']);
	const rows = screen.getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell').map((c) => c.textContent?.trim()));
	expect(rows).toEqual([
		[fmtTime(created, null), 'Change set of 2 steps', 'Needs attention', ''],
		[fmtTime(finished, null), 'Batch of 1 step', 'Done', fmtTime(finished, null)]
	]);
	expect(screen.getByRole('link', { name: fmtTime(created, null) })).toHaveAttribute('href', '/operations/activity/op-1?from=kind%3Dchange-set%26status%3Dneeds_attention');
});

it('the filters are selects with the words', async () => {
	serve(() => listed([]));
	render(List);
	expect(await screen.findByText('No operations.')).toBeInTheDocument();
	const options = (label: string) => within(screen.getByLabelText(label)).getAllByRole('option').map((o) => [o.getAttribute('value'), o.textContent]);
	expect(options('Kind')).toEqual([['', 'All'], ['batch', 'Batch'], ['dns-records', 'DNS records'], ['change-set', 'Change set'], ['deployment', 'Deployment']]);
	expect(options('Status')).toEqual([['', 'All'], ['running', 'Running'], ['done', 'Done'], ['failed', 'Failed'], ['cancelled', 'Cancelled'], ['needs_attention', 'Needs attention']]);
});

it('the list reads again on the event operation and after a reconnect', async () => {
	let title = 'first';
	serve(() => listed([{ id: 'op-1', kind: 'batch', status: 'running', created, title }]));
	render(List);
	await screen.findByText('first');
	title = 'second';
	FakeES.last.emit('operation', { id: 'op-9' });
	expect(await screen.findByText('second')).toBeInTheDocument();
	title = 'third';
	FakeES.last.onopen?.();
	expect(await screen.findByText('third')).toBeInTheDocument();
});

// ---- the page
const SECRET = 'c2VjcmV0LXZhbHVl';
const changeSet = (extra: object = {}) => ({
	id: 'op-1', kind: 'change-set', status: 'running', stage: 'staged', created, actor: 'tok-1', via: 'session', revision: 'r1',
	problems: [], dns: { zones: [], waiting: 0, left: [] }, title: 'Change set of 2 steps', actions: [],
	answer: {
		etag: '"d2"', changed: true, pre_existing: [],
		results: [{ index: 0, status: 201, summary: 'host a added' }, { index: 1, status: 201, summary: 'host b added' }],
		warnings: [{ check: 'W1', subject: 'host a', severity: 'warning', message: 'no reverse zone', step: 0 }],
		effects: [{ subject: 'host a', key: 'ip', new: '10.0.0.5' }]
	},
	...extra
});
/** show renders the page of one operation; op() is what each read answers. */
function show(op: () => object, other: (c: Call) => Response = () => new Response(null, { status: 500 })) {
	const calls = serve((c) => (c.method === 'GET' && c.path === '/v1/operations/op-1' ? Response.json(op()) : other(c)));
	render(Detail);
	return calls;
}
const stages = () => within(screen.getByRole('list', { name: 'Stages' })).getAllByRole('listitem').map((l) => l.textContent?.replace(/\s+/g, ' ').trim());
const three = (a: string, b: string, c: string) => [`Staged: ${a}`, `Deployed: ${b}`, `DNS records: ${c}`];

it('a change set shows title, status, times, who, results, warnings and effects', async () => {
	show(() => changeSet({ status: 'done', stage: 'dns', finished, deployment: 'dep-1' }));
	expect(await screen.findByRole('heading', { level: 1, name: 'Change set of 2 steps' })).toBeInTheDocument();
	expect(screen.getByText('Done', { selector: '.chip' })).toBeInTheDocument();
	expect(screen.getByText(fmtTime(created, null))).toBeInTheDocument();
	expect(screen.getByText(fmtTime(finished, null))).toBeInTheDocument();
	expect(screen.getByText('host b added')).toBeInTheDocument();
	expect(screen.getByText(/no reverse zone/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: 'Effects' })).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Deployment' })).toHaveAttribute('href', '/operations/deployments/dep-1/details');
	expect(screen.queryByRole('link', { name: 'Draft' })).toBeNull();
});

it.each([
	[{ status: 'running', stage: 'staged' }, three('done', 'waiting', 'waiting')],
	[{ status: 'running', stage: 'deploying' }, three('done', 'running', 'waiting')],
	[{ status: 'running', stage: 'dns' }, three('done', 'done', 'running')],
	[{ status: 'done', stage: 'dns' }, three('done', 'done', 'done')],
	[{ status: 'failed', stage: 'staged' }, three('done', 'failed', 'stopped')],
	[{ status: 'failed', stage: 'deploying' }, three('done', 'failed', 'stopped')],
	[{ status: 'failed', stage: 'dns' }, three('done', 'done', 'failed')],
	[{ status: 'needs_attention', stage: 'staged', reason: 'not_deployed' }, three('done', 'stopped', 'waiting')],
	[{ status: 'needs_attention', stage: 'deploying', reason: 'interrupted' }, three('done', 'stopped', 'waiting')],
	[{ status: 'done', stage: 'staged', reason: 'deployed_otherwise' }, three('done', 'done', 'stopped')],
	[{ status: 'done', stage: 'deploying', reason: 'acknowledged' }, three('done', 'done', 'stopped')],
	[{ status: 'cancelled', stage: 'staged', reason: 'discarded' }, three('done', 'stopped', 'stopped')],
	[{ status: 'cancelled', stage: 'staged', reason: 'discarded_otherwise' }, three('done', 'stopped', 'stopped')],
	[{ status: 'cancelled', stage: 'deploying', reason: 'acknowledged' }, three('done', 'stopped', 'stopped')]
])('the stages of %o', async (state, want) => {
	show(() => changeSet(state));
	await screen.findByRole('list', { name: 'Stages' });
	expect(stages()).toEqual(want);
});

it.each([
	['deployed_otherwise', 'The draft that held it was deployed.'],
	['discarded', 'Discarded.'],
	['discarded_otherwise', 'The draft was reset or replaced.'],
	['acknowledged', 'Checked by a person.']
])('closed with %s says so', async (reason, words) => {
	show(() => changeSet({ status: 'cancelled', reason, finished }));
	expect(await screen.findByText(words)).toBeInTheDocument();
});

it('a failed change set shows the problem, its lines and the way to the draft', async () => {
	show(() => changeSet({ status: 'failed', stage: 'deploying', problem: { code: 'x', message: 'dhcpd refused it' }, problems: ['line 1', 'line 2'] }));
	expect(await screen.findByText('dhcpd refused it')).toBeInTheDocument();
	expect(screen.getByText(/line 1\s+line 2/)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Draft' })).toHaveAttribute('href', '/operations/draft/diff');
	expect(screen.queryByRole('link', { name: 'Deployment' })).toBeNull();
});

it('the DNS part shows zones, waiting jobs and records left', async () => {
	show(() => changeSet({ status: 'done', stage: 'dns', dns: { zones: ['a.example', 'b.example'], waiting: 2, left: ['x.a.example A'] } }));
	expect(await screen.findByText('a.example, b.example')).toBeInTheDocument();
	expect(screen.getByText('2 jobs waiting')).toBeInTheDocument();
	expect(screen.getByText('x.a.example A')).toBeInTheDocument();
});

const NOT_DEPLOYED = 'Mooring stopped before the deployment began. The change is in the draft; nothing was deployed.';
const INTERRUPTED = 'The deployment did not end cleanly. Check the live file and dhcpd before anything else.';
const open = (reason: string, actions: string[]) => changeSet({ status: 'needs_attention', stage: reason === 'interrupted' ? 'deploying' : 'staged', reason, actions });

it.each([
	['Deploy', 'deploy', 'Deploy the staged change set now? dhcpd restarts.'],
	['Discard', 'discard', 'Discard the staged change set? The draft goes back to what is deployed.']
])('%s asks first, then answers and reads again', async (label, action, question) => {
	let answered = false;
	const calls = show(
		() => (answered ? changeSet({ status: 'done', stage: 'dns', finished }) : open('not_deployed', ['deploy', 'discard'])),
		() => {
			answered = true;
			return Response.json(changeSet(), { status: action === 'deploy' ? 202 : 200 });
		}
	);
	expect(await screen.findByText(NOT_DEPLOYED)).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'I have checked it' })).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: label }));
	expect(screen.getByRole('dialog', { name: question })).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0);
	await fireEvent.click(screen.getByRole('button', { name: label }));
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: label }));
	await waitFor(() => expect(screen.queryByText(NOT_DEPLOYED)).toBeNull());
	expect(calls.filter((c) => c.method === 'POST')).toEqual([{ method: 'POST', path: '/v1/operations/op-1/resolve', search: '', body: { action } }]);
});

it('an interrupted one offers only "I have checked it", with the drift page', async () => {
	const calls = show(() => open('interrupted', ['acknowledge']), () => Response.json(changeSet()));
	expect(await screen.findByText(INTERRUPTED)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Drift page' })).toHaveAttribute('href', '/operations/drift');
	expect(screen.queryByRole('button', { name: 'Deploy' })).toBeNull();
	expect(screen.queryByRole('button', { name: 'Discard' })).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: 'I have checked it' }));
	await waitFor(() => expect(calls.filter((c) => c.method === 'POST').map((c) => c.body)).toEqual([{ action: 'acknowledge' }]));
});

it('a refused answer is shown and the buttons work again', async () => {
	show(() => open('not_deployed', ['deploy', 'discard']), () => Response.json({ status: 409, title: 'refused', errors: [{ code: 'draft_changed', message: 'the draft was changed since' }] }, { status: 409 }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Discard' }));
	expect(await screen.findByText('the draft was changed since')).toBeInTheDocument();
	await waitFor(() => expect(screen.getByRole('button', { name: 'Discard' })).toBeEnabled());
});

it('a running one becomes done when its event arrives; another id changes nothing', async () => {
	let status = 'running';
	const calls = show(() => changeSet({ status, stage: status === 'done' ? 'dns' : 'deploying' }));
	await screen.findByText('Running', { selector: '.chip' });
	status = 'done';
	FakeES.last.emit('operation', { id: 'op-2' });
	await new Promise((r) => setTimeout(r, 20));
	expect(calls).toHaveLength(1);
	FakeES.last.emit('operation', { id: 'op-1' });
	expect(await screen.findByText('Done', { selector: '.chip' })).toBeInTheDocument();
});

it('the dns event reads a running one again, not an ended one; a reconnect reads either', async () => {
	let status = 'running';
	const calls = show(() => changeSet({ status, stage: 'dns' }));
	await screen.findByText('Running', { selector: '.chip' });
	status = 'done';
	FakeES.last.emit('dns');
	await screen.findByText('Done', { selector: '.chip' });
	const n = calls.length;
	FakeES.last.emit('dns');
	await new Promise((r) => setTimeout(r, 20));
	expect(calls).toHaveLength(n);
	FakeES.last.onopen?.();
	await waitFor(() => expect(calls.filter((c) => c.path === '/v1/operations/op-1')).toHaveLength(n + 1));
});

it('a gone operation says so, with the way back to the list as it was', async () => {
	pg.url = new URL('http://x/operations/activity/op-1?from=status%3Ddone');
	serve(() => Response.json({ status: 404, errors: [] }, { status: 404 }));
	render(Detail);
	expect(await screen.findByText('Removed by retention, or never existed.')).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'All activity' })).toHaveAttribute('href', '/operations/activity?status=done');
	expect(within(screen.getByRole('navigation', { name: 'Path' })).getByRole('link', { name: 'Activity' })).toHaveAttribute('href', '/operations/activity?status=done');
});

const records = (host: object, dns: object, extra: object = {}) => ({ id: 'op-1', kind: 'dns-records', status: 'running', stage: '', created, title: 'Remove the DNS records of a', host, action: 'remove', dns, ...extra });

it('DNS records: the host links to its reservation when it exists; zones, waiting and left', async () => {
	show(() => records({ id: 'host=0a', name: 'a' }, { zones: ['a.example'], waiting: 1, left: ['a.a.example A'] }, { status: 'done' }), (c) => (c.path === '/v1/reservations/host=0a' ? Response.json({ id: 'host=0a' }) : new Response(null, { status: 500 })));
	expect(await screen.findByRole('link', { name: 'a' })).toHaveAttribute('href', '/network/reservations/host=0a/general');
	expect(screen.getByText('Remove')).toBeInTheDocument();
	expect(screen.getByText('a.example')).toBeInTheDocument();
	expect(screen.getByText('1 job waiting')).toBeInTheDocument();
	expect(screen.getByText('a.a.example A')).toBeInTheDocument();
});

it('DNS records: a host that is gone has no link, and ended jobs have their words for the zones', async () => {
	const calls = show(() => records({ id: 'host=0a', name: 'a' }, { zones: [], waiting: 0, left: [] }, { status: 'done', finished }), () => new Response(null, { status: 404 }));
	expect(await screen.findByText('None listed: every job has ended.')).toBeInTheDocument();
	await waitFor(() => expect(calls.some((c) => c.path === '/v1/reservations/host=0a')).toBe(true));
	expect(screen.queryByRole('link', { name: 'a' })).toBeNull();
	expect(screen.getByText('None', { selector: 'dd' })).toBeInTheDocument();
});

it('a batch shows its results, warnings and effects', async () => {
	show(() => ({ id: 'op-1', kind: 'batch', status: 'done', stage: '', created, finished, title: 'Batch of 2 steps', answer: changeSet().answer }));
	expect(await screen.findByText('host a added')).toBeInTheDocument();
	expect(screen.getByText(/no reverse zone/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: 'Effects' })).toBeInTheDocument();
	expect(screen.queryByRole('list', { name: 'Stages' })).toBeNull();
});

it('only what the page names is shown of the stored answer: no secret', async () => {
	const answer = { ...changeSet().answer, results: [{ index: 0, status: 201, summary: 'key k added', body: { secret: SECRET } }], secret: SECRET };
	show(() => changeSet({ answer }));
	await screen.findByText('key k added');
	expect(document.body.innerHTML).not.toContain(SECRET);
});

it.each([
	['session', 'Web page'],
	['bearer', 'API token'],
	['lifecycle', 'lifecycle']
])('by whom: via %s reads %s, the id only as the title', async (via, words) => {
	show(() => changeSet({ actor: 'tok-1', via }));
	const by = await screen.findByText(words, { selector: 'dd' });
	expect(by).toHaveAttribute('title', 'tok-1');
	expect(document.body.textContent).not.toContain('tok-1');
});

it.each([
	['a change set', (status: string, left: string[]) => changeSet({ status, stage: 'dns', dns: { zones: ['a.example'], waiting: 0, left } })],
	['DNS records work', (status: string, left: string[]) => records({ id: 'host=0a', name: 'a' }, { zones: [], waiting: 0, left }, { status })]
])('records left of %s: no row while running, None once ended without any', async (_, of) => {
	let status = 'running';
	show(() => of(status, []), () => new Response(null, { status: 404 }));
	await screen.findByText('Zones');
	expect(screen.queryByText('Records left')).toBeNull();
	status = 'done';
	FakeES.last.emit('operation', { id: 'op-1' });
	expect(await screen.findByText('Records left')).toBeInTheDocument();
	expect(screen.getByText('None', { selector: 'dd' })).toBeInTheDocument();
});
