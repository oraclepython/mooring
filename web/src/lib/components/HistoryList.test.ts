import { fmtTime } from '../time';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const refresh = vi.hoisted(() => vi.fn());
vi.mock('../stores/draft', () => ({ refreshDraft: () => refresh() }));
import HistoryList from './HistoryList.svelte';

const entry = (n: number, over: Record<string, unknown> = {}) => ({
	id: `h${n}`, deployment_id: 'd1', revision_id: 'r1', cause: 'deploy', by: 'manual', actor: 'tok1', via: '', entity: `host=${n}`, kind: 'host',
	name: 'name' + n, mac: 'aa:bb:cc:00:00:0' + n, action: 'changed', reason: '', time: new Date(Date.UTC(2026, 11, 10, 10, 0, n)).toISOString(),
	ips: ['10.0.0.' + n, '10.0.1.' + n], changes: [{ path: 'fixed-address', kind: 'changed', before: '10.0.0.1', after: '10.0.0.9' }], before: null, after: null, ...over
});
type Call = { method: string; url: URL; ifMatch: string | null };
let calls: Call[] = [];
function stub(handler: (c: Call) => Response | Promise<Response> | undefined) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const url = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const c = { method: req.method, url, ifMatch: req.headers.get('If-Match') };
		calls.push(c);
		if (c.method === 'GET' && url.pathname === '/v1/draft') return Response.json({ changes: [], warnings: [] }, { headers: { ETag: '"d1"' } });
		return (await handler(c)) ?? Response.json({ items: [], next: '' });
	});
}
const lists = () => calls.filter((c) => c.url.pathname === '/v1/history');
beforeEach(() => {
	calls = [];
	refresh.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('renders rows with local time, actor and joined IPs', async () => {
	stub(() => Response.json({ items: [entry(1)], next: '' }));
	render(HistoryList);
	expect(await screen.findByText('name1')).toBeInTheDocument();
	expect(screen.getByText(fmtTime(Date.UTC(2026, 11, 10, 10, 0, 1)))).toBeInTheDocument();
	expect(screen.getByText('tok1')).toBeInTheDocument();
	expect(screen.getByText('10.0.0.1, 10.0.1.1')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
});

it('a backfilled row shows "before history" as actor', async () => {
	stub(() => Response.json({ items: [entry(1, { actor: '', reason: 'recorded before the change history existed (backfill)' })], next: '' }));
	render(HistoryList);
	expect(await screen.findByText('before history')).toBeInTheDocument();
});

it('sends q, by, cause and since as query params', async () => {
	stub(() => undefined);
	render(HistoryList);
	await vi.waitFor(() => expect(lists()).toHaveLength(1));
	await fireEvent.input(screen.getByLabelText('Search name, IP or MAC'), { target: { value: 'nas' } });
	await fireEvent.change(screen.getByLabelText('By'), { target: { value: 'manual' } });
	await fireEvent.change(screen.getByLabelText('Cause'), { target: { value: 'restore' } });
	await fireEvent.input(screen.getByLabelText('Since'), { target: { value: '2026-12-01' } });
	await fireEvent.input(screen.getByLabelText('Until'), { target: { value: '2026-12-02' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await vi.waitFor(() => expect(lists()).toHaveLength(2));
	const p = lists()[1].url.searchParams;
	expect(p.get('q')).toBe('nas');
	expect(p.get('by')).toBe('manual');
	expect(p.get('cause')).toBe('restore');
	expect(p.get('since')).toBe(new Date(2026, 11, 1).toISOString());
	expect(p.get('until')).toBe(new Date(2026, 11, 3).toISOString());
	expect(lists()[0].url.searchParams.has('by')).toBe(false);
});

it('entity fixes the filter and hides the search box', async () => {
	stub(() => undefined);
	render(HistoryList, { entity: 'host=abc' });
	await vi.waitFor(() => expect(lists()).toHaveLength(1));
	expect(lists()[0].url.searchParams.get('entity')).toBe('host=abc');
	expect(screen.queryByLabelText('Search name, IP or MAC')).toBeNull();
	expect(screen.getByLabelText('By')).toBeInTheDocument();
});

it('Load more passes before', async () => {
	stub((c) => (c.url.searchParams.get('before') === 'c1' ? Response.json({ items: [entry(1)], next: '' }) : Response.json({ items: [entry(2)], next: 'c1' })));
	render(HistoryList);
	await fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
	expect(await screen.findByText('name1')).toBeInTheDocument();
	expect(screen.getByText('name2')).toBeInTheDocument();
});

it('drops a stale answer', async () => {
	let release: (r: Response) => void = () => {};
	let n = 0;
	stub(() => {
		n++;
		if (n === 1) return new Promise<Response>((res) => (release = res));
		return Response.json({ items: [entry(2)], next: '' });
	});
	render(HistoryList);
	await vi.waitFor(() => expect(lists()).toHaveLength(1));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	expect(await screen.findByText('name2')).toBeInTheDocument();
	release(Response.json({ items: [entry(1)], next: '' }));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByText('name1')).toBeNull();
	expect(screen.getByText('name2')).toBeInTheDocument();
});

it('shows an error problem', async () => {
	stub(() => Response.json({ title: 'Bad things', status: 500 }, { status: 500 }));
	render(HistoryList);
	expect(await screen.findByText(/Bad things/)).toBeInTheDocument();
});

it('expanding a row shows its field changes', async () => {
	stub(() => Response.json({ items: [entry(1)], next: '' }));
	render(HistoryList);
	const b = await screen.findByRole('button', { name: /name1|Show changes/ });
	expect(b).toHaveAttribute('aria-expanded', 'false');
	expect(screen.queryByText(/fixed-address/)).toBeNull();
	await fireEvent.click(b);
	expect(b).toHaveAttribute('aria-expanded', 'true');
	expect(screen.getByText(/fixed-address/)).toBeInTheDocument();
	expect(screen.getByText(/10\.0\.0\.9/)).toBeInTheDocument();
});

it('Restore only on host deleted or changed', async () => {
	stub(() =>
		Response.json({
			items: [entry(1, { action: 'deleted' }), entry(2, { action: 'changed' }), entry(3, { action: 'added' }), entry(4, { action: 'deleted', kind: 'subnet' })],
			next: ''
		})
	);
	render(HistoryList);
	await screen.findByText('name1');
	expect(screen.getAllByRole('button', { name: 'Restore as draft' })).toHaveLength(2);
});

it('restore: confirm, POST with If-Match, refresh the draft, show the diff link', async () => {
	stub((c) => (c.method === 'POST' ? Response.json({ etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [], new_id: true }, { status: 201 }) : Response.json({ items: [entry(1, { action: 'deleted' })], next: '' })));
	render(HistoryList);
	await fireEvent.click(await screen.findByRole('button', { name: 'Restore as draft' }));
	expect(screen.getByText('Restore name1 into the draft?')).toBeInTheDocument();
	expect(calls.some((c) => c.method === 'POST')).toBe(false);
	await fireEvent.click(screen.getByRole('button', { name: 'Restore' }));
	expect(await screen.findByRole('link', { name: 'Review the draft diff' })).toHaveAttribute('href', '/operations/draft/diff');
	const post = calls.find((c) => c.method === 'POST')!;
	expect(post.url.pathname).toBe('/v1/history/h1/restore');
	expect(post.ifMatch).toBe('"d1"');
	expect(refresh).toHaveBeenCalled();
	expect(screen.getByText(/restored with a new id/)).toBeInTheDocument();
	expect(screen.queryByText(/Its comments are not restored/)).toBeNull();
});

it('a restore problem is shown under the row', async () => {
	stub((c) => (c.method === 'POST' ? Response.json({ title: 'Entity gone', status: 409, code: 'entity_gone' }, { status: 409 }) : Response.json({ items: [entry(1)], next: '' })));
	render(HistoryList);
	await fireEvent.click(await screen.findByRole('button', { name: 'Restore as draft' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Restore' }));
	expect(await screen.findByText(/Entity gone/)).toBeInTheDocument();
	expect(refresh).not.toHaveBeenCalled();
});

it('restore: a network failure shows a problem under the row', async () => {
	stub((c) => {
		if (c.method === 'POST') throw new TypeError('network down');
		return Response.json({ items: [entry(1, { action: 'deleted' })], next: '' });
	});
	render(HistoryList);
	await fireEvent.click(await screen.findByRole('button', { name: 'Restore as draft' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Restore' }));
	expect(await screen.findByText(/The restore request failed/)).toBeInTheDocument();
	expect(screen.queryByRole('link', { name: 'Review the draft diff' })).toBeNull();
});

it('Load more pages with the applied query, not the edited one', async () => {
	stub((c) => (c.url.searchParams.get('before') ? Response.json({ items: [entry(1)], next: '' }) : Response.json({ items: [entry(2)], next: 'c1' })));
	render(HistoryList);
	await screen.findByText('name2');
	await fireEvent.input(screen.getByLabelText('Search name, IP or MAC'), { target: { value: 'nas' } });
	await fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
	await vi.waitFor(() => expect(lists()).toHaveLength(2));
	expect(lists()[1].url.searchParams.get('before')).toBe('c1');
	expect(lists()[1].url.searchParams.has('q')).toBe(false);
});

it('a failed reload clears the stale rows', async () => {
	let n = 0;
	stub(() => (++n === 1 ? Response.json({ items: [entry(1)], next: '' }) : Response.json({ title: 'Bad things', status: 500 }, { status: 500 })));
	render(HistoryList);
	await screen.findByText('name1');
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	expect(await screen.findByText(/Bad things/)).toBeInTheDocument();
	expect(screen.queryByText('name1')).toBeNull();
});

it('shows the gaps band with a deployment link', async () => {
	stub(() => Response.json({ items: [entry(1)], next: '', gaps: [{ id: 'g1', time: '2026-12-10T10:00:00Z', kind: 'hook-failed', deployment_id: 'd9', revision_id: 'r9', detail: 'disk full' }], backfilling: false }));
	render(HistoryList);
	const band = await screen.findByRole('alert');
	expect(band).toHaveTextContent('The change history may be incomplete');
	expect(band).toHaveTextContent('were not recorded');
	expect(band).toHaveTextContent('disk full');
	expect(screen.getByRole('link', { name: 'deployment' })).toHaveAttribute('href', '/operations/deployments/d9');
});

it('no band and no backfill line without gaps', async () => {
	stub(() => Response.json({ items: [], next: '', gaps: [], backfilling: false }));
	render(HistoryList);
	await vi.waitFor(() => expect(lists().length).toBe(1));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByRole('alert')).toBeNull();
	expect(screen.queryByText(/still being filled in/)).toBeNull();
});

it('shows the backfill line', async () => {
	stub(() => Response.json({ items: [], next: '', gaps: [], backfilling: true }));
	render(HistoryList);
	expect(await screen.findByText(/Earlier changes are still being filled in/)).toBeInTheDocument();
});

it('a restore that leaves comments says so', async () => {
	stub((c) => (c.method === 'POST' ? Response.json({ id: 'x', not_restored: ['comments'] }, { status: 201 }) : Response.json({ items: [entry(1, { action: 'deleted' })], next: '' })));
	render(HistoryList);
	await fireEvent.click(await screen.findByRole('button', { name: 'Restore as draft' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Restore' }));
	expect(await screen.findByText(/Its comments are not restored/)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Comments' })).toHaveAttribute('href', '/config/comments');
});

it('a failed reload clears the gaps band', async () => {
	let n = 0;
	stub(() => (++n === 1
		? Response.json({ items: [entry(1)], next: '', gaps: [{ id: 'g1', time: '2026-12-10T10:00:00Z', kind: 'hook-failed', deployment_id: 'd9', revision_id: 'r9', detail: '' }], backfilling: true })
		: Response.json({ title: 'boom' }, { status: 500 })));
	render(HistoryList);
	expect(await screen.findByText(/may be incomplete/)).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await vi.waitFor(() => expect(screen.queryByText(/may be incomplete/)).toBeNull());
	expect(screen.queryByText(/still being filled in/)).toBeNull();
});
