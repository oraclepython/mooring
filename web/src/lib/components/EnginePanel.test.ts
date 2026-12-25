import { render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import { fmtTime } from '../time';
import EnginePanel from './EnginePanel.svelte';

const checked = '2026-12-25T12:00:00Z';
const started = '2026-12-25T10:00:00Z';
const since = '2026-12-25T11:00:00Z';
const work = (status: string, kind = 'batch', id = 'op-1') => ({ id, operation: id, operation_known: true, kind, status, started });
const left = (more = {}) => ({ code: 'suspended', message: 'DBOS has suspended this work.', workflow: 'op-7', operation: 'op-7', operation_known: true, kind: 'deployment', status: 'suspended', since, ...more });
const state = (more: Record<string, unknown> = {}) => {
	const s = { checked, open: [] as unknown[], problems: [] as unknown[], ...more };
	return { open_total: s.open.length, problems_total: s.problems.length, ...s };
};
const line = (words: string, at = checked) => `Background work: ${words}. Checked ${fmtTime(at, null)}.`;

/** Each request waits until the test answers it, or takes `answer` at once. */
function serve(answer?: () => Response) {
	const calls: { path: string; reply: (r: Response) => void }[] = [];
	vi.stubGlobal('fetch', (req: Request) =>
		new Promise<Response>((reply) => {
			calls.push({ path: new URL(req.url).pathname, reply });
			if (answer) reply(answer());
		}));
	return calls;
}
const shown = async (body: unknown) => {
	serve(() => Response.json(body));
	const r = render(EnginePanel, { changes: 0 });
	await screen.findAllByText(/Background work|Work is left over/);
	return r;
};
const settle = () => new Promise((r) => setTimeout(r, 20));
const text = (e: Element | null) => e?.textContent?.replace(/\s+/g, ' ').trim();

afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

it('shows nothing while the first read runs, then one line when nothing is open', async () => {
	const calls = serve();
	const { container } = render(EnginePanel, { changes: 0 });
	await settle();
	expect(calls.map((c) => c.path)).toEqual(['/api/v1/engine']);
	expect(text(container)).toBe('');
	calls[0].reply(Response.json(state()));
	const p = await screen.findByText(line('nothing open, nothing left over'));
	expect(p).toHaveClass('muted');
	expect(container.querySelector('details')).toBeNull();
	expect(screen.queryByRole('alert')).toBeNull();
});

it('folds the open work: what, status in words and started', async () => {
	const open = [work('pending', 'batch', 'a'), work('enqueued', 'dns-records', 'b'), work('delayed', 'change-set', 'c'), work('suspended', 'deployment', 'd'), work('recovery_used_up', 'other', 'e')];
	const { container } = await shown(state({ open }));
	const details = container.querySelector('details')!;
	expect(details.open).toBe(false);
	expect(text(details.querySelector('summary'))).toBe(line('5 open, nothing left over'));
	const table = within(details);
	expect(table.getAllByRole('columnheader', { hidden: true }).map((h) => h.textContent)).toEqual(['What', 'Status', 'Started']);
	const rows = table.getAllByRole('row', { hidden: true }).slice(1).map((r) => within(r).getAllByRole('cell', { hidden: true }).map(text));
	const at = fmtTime(started, null);
	expect(rows).toEqual([
		['Batch', 'Running', at],
		['DNS records', 'Queued', at],
		['Change set', 'Delayed', at],
		['Deployment', 'Suspended', at],
		['Other', 'Given up', at]
	]);
	expect(screen.queryByRole('alert')).toBeNull();
});

it('says "1 open" for one', async () => {
	const { container } = await shown(state({ open: [work('pending')] }));
	expect(text(container.querySelector('summary'))).toBe(line('1 open, nothing left over'));
});

it('warns about what is left over, with a link only to an operation that exists', async () => {
	const problems = [left(), left({ operation: 'gone-1', operation_known: false, kind: 'other', message: 'Mooring has no operation for it.' })];
	const { container } = await shown(state({ problems }));
	const alert = screen.getByRole('alert');
	expect(alert).toHaveClass('warn');
	expect(within(alert).getByRole('heading', { name: 'Work is left over in DBOS' })).toBeInTheDocument();
	const items = within(alert).getAllByRole('listitem');
	expect(items.map(text)).toEqual([
		`Deployment: DBOS has suspended this work. since ${fmtTime(since, null)} · Open the operation`,
		`Other: Mooring has no operation for it. since ${fmtTime(since, null)} · gone-1`
	]);
	expect(within(items[0]).getByRole('link', { name: 'Open the operation' })).toHaveAttribute('href', '/operations/activity/op-7');
	expect(within(items[1]).queryByRole('link')).toBeNull();
	expect(container.querySelector('details')).toBeNull();
	expect(container.textContent).not.toContain('nothing left over');
});

it('puts the open work under the warning, without saying that nothing is left over', async () => {
	const { container } = await shown(state({ open: [work('suspended')], problems: [left()] }));
	const details = container.querySelector('details')!;
	expect(details.open).toBe(false);
	expect(text(details.querySelector('summary'))).toBe(line('1 open'));
	expect(screen.getByRole('alert').compareDocumentPosition(details) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

it('says how many more there are than it lists', async () => {
	await shown(state({ open: [work('pending')], open_total: 103, problems: [left()], problems_total: 5 }));
	expect(within(screen.getByRole('alert')).getByText('and 4 more')).toBeInTheDocument();
	expect(screen.getByText('and 102 more')).toBeInTheDocument();
	expect(screen.getByText(line('103 open'))).toBeInTheDocument();
});

it('shows kind and message as text', async () => {
	const { container } = await shown(state({ problems: [left({ message: '<b>bold</b>', operation: '<b>id</b>', operation_known: false })] }));
	expect(screen.getByRole('alert').textContent).toContain('<b>bold</b>');
	expect(screen.getByRole('alert').textContent).toContain('<b>id</b>');
	expect(container.querySelector('b')).toBeNull();
});

it.each([
	['a refusal with a title', () => Response.json({ title: 'DBOS is not set up' }, { status: 503 }), 'DBOS is not set up'],
	['a refusal without words', () => new Response('', { status: 500 }), 'DBOS could not be read, so it is not known whether anything is left over'],
	['an unreadable answer', () => new Response('{', { status: 200, headers: { 'content-type': 'application/json' } }), 'DBOS could not be read, so it is not known whether anything is left over'],
	['no answer', () => Response.error(), 'No answer from the API; check the connection and reload.']
])('warns on %s and drops the earlier answer', async (_, failure, words) => {
	let fail = false;
	serve(() => (fail ? failure() : Response.json(state({ problems: [left()] }))));
	const { container, rerender } = render(EnginePanel, { changes: 0 });
	await screen.findByRole('heading', { name: 'Work is left over in DBOS' });
	fail = true;
	await rerender({ changes: 1 });
	await waitFor(() => expect(text(container)).toBe(words));
	expect(screen.getByRole('alert')).toHaveClass('warn');
});

it('reads again when the counter moves, once for a burst during a read, and drops the older answer', async () => {
	const calls = serve();
	const { container, rerender } = render(EnginePanel, { changes: 0 });
	for (const changes of [1, 2, 3]) await rerender({ changes });
	await settle();
	expect(calls).toHaveLength(1);
	calls[0].reply(Response.json(state({ open: [work('pending')] })));
	await waitFor(() => expect(calls).toHaveLength(2));
	await settle();
	expect(text(container)).toBe(''); // superseded before it arrived
	calls[1].reply(Response.json(state()));
	await screen.findByText(line('nothing open, nothing left over'));
	await settle();
	expect(calls).toHaveLength(2);
	await rerender({ changes: 4 });
	await waitFor(() => expect(calls).toHaveLength(3));
});

it('does not read again without an event', async () => {
	vi.useFakeTimers();
	const calls = serve(() => Response.json(state({ open: [work('pending')], problems: [left()] })));
	render(EnginePanel, { changes: 0 });
	await vi.advanceTimersByTimeAsync(10 * 60_000);
	expect(calls).toHaveLength(1);
});
