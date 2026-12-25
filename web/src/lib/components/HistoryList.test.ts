import { fmtTime } from '../time';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const refresh = vi.hoisted(() => vi.fn());
vi.mock('../stores/draft', () => ({ refreshDraft: () => refresh() }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../testing-page.svelte';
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
	pg.url = new URL('http://x/monitoring/history');
	vi.mocked(goto).mockReset();
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(String(to), pg.url);
	});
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
	expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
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

const paged = (items: unknown[], total: number, more: Record<string, unknown> = {}) => Response.json({ items, next: '', page: { total, offset: 0, limit: 25, next: '' }, ...more });
const asked = (i: number) => Object.fromEntries(lists().at(i)!.url.searchParams);

it('page 2 asks for offset 25 with the applied filters, not the edited ones; Apply goes back to 0', async () => {
	stub(() => paged([entry(1)], 60));
	pg.url = new URL('http://x/monitoring/history?by=manual');
	render(HistoryList);
	await screen.findByText('name1');
	await fireEvent.input(screen.getByLabelText('Search name, IP or MAC'), { target: { value: 'nas' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await vi.waitFor(() => expect(lists()).toHaveLength(2));
	expect(asked(1)).toEqual({ by: 'manual', limit: '25', offset: '25' });
	expect((screen.getByLabelText('Search name, IP or MAC') as HTMLInputElement).value).toBe('nas');
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await vi.waitFor(() => expect(lists()).toHaveLength(3));
	expect(asked(2)).toEqual({ q: 'nas', by: 'manual', limit: '25', offset: '0' });
});

it('the address fills the inputs, and Back empties them', async () => {
	stub(() => undefined);
	pg.url = new URL('http://x/monitoring/history?q=nas&by=automatic&cause=restore&since=2026-12-01&until=2026-12-02');
	render(HistoryList);
	await vi.waitFor(() => expect(lists()).toHaveLength(1));
	const value = (l: string) => (screen.getByLabelText(l) as HTMLInputElement).value;
	const labels = ['Search name, IP or MAC', 'By', 'Cause', 'Since', 'Until'];
	expect(labels.map(value)).toEqual(['nas', 'automatic', 'restore', '2026-12-01', '2026-12-02']);
	expect(lists()[0].url.searchParams.get('since')).toBe(new Date(2026, 11, 1).toISOString());
	pg.url = new URL('http://x/monitoring/history');
	await vi.waitFor(() => expect(labels.map(value)).toEqual(['', '', '', '', '']));
});

it('a date in the address that is no date is left out', async () => {
	stub(() => paged([entry(1)], 1));
	pg.url = new URL('http://x/monitoring/history?since=yesterday');
	render(HistoryList);
	expect(await screen.findByText('name1')).toBeInTheDocument();
	expect(lists()[0].url.searchParams.has('since')).toBe(false);
});

it('on an entity the from parameter is kept and q is not a filter', async () => {
	stub(() => paged([entry(1)], 60));
	pg.url = new URL('http://x/network/reservations/host=abc/history?from=%3Foffset%3D25&q=zz');
	render(HistoryList, { entity: 'host=abc' });
	await screen.findByText('name1');
	expect(lists()[0].url.searchParams.has('q')).toBe(false);
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(goto).toHaveBeenLastCalledWith('/network/reservations/host=abc/history?from=%3Foffset%3D25&offset=25', { reset: false });
});

it('the gaps and the backfill line come with every page; an open row stays open', async () => {
	stub((c) => {
		const later = c.url.searchParams.get('offset') !== '0';
		return paged([entry(1)], 60, later ? { gaps: [], backfilling: false } : { gaps: [{ id: 'g1', time: '2026-12-10T10:00:00Z', kind: 'hook-failed', detail: '' }], backfilling: true });
	});
	render(HistoryList);
	expect(await screen.findByText(/may be incomplete/)).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: /Show changes/ }));
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await vi.waitFor(() => expect(screen.queryByText(/may be incomplete/)).toBeNull());
	expect(screen.queryByText(/still being filled in/)).toBeNull();
	expect(screen.getByRole('button', { name: /Show changes/ })).toHaveAttribute('aria-expanded', 'true');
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
	await fireEvent.change(screen.getByLabelText('By'), { target: { value: 'manual' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	expect(await screen.findByText('name2')).toBeInTheDocument();
	release(Response.json({ items: [entry(1)], next: '', gaps: [], backfilling: true }));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByText('name1')).toBeNull();
	expect(screen.getByText('name2')).toBeInTheDocument();
	expect(screen.queryByText(/still being filled in/)).toBeNull();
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

it('a failed reload keeps the rows and shows the problem', async () => {
	let n = 0;
	stub(() => (++n === 1 ? Response.json({ items: [entry(1)], next: '' }) : Response.json({ title: 'Bad things', status: 500 }, { status: 500 })));
	render(HistoryList);
	await screen.findByText('name1');
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	expect(await screen.findByText(/Bad things/)).toBeInTheDocument();
	expect(screen.getByText('name1')).toBeInTheDocument();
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
