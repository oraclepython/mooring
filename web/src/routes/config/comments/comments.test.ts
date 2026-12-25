import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../../lib/testing';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './+page.svelte';
import { batch, clear } from '../../../lib/stores/batch';
import { get } from 'svelte/store';

const c1 = { id: 'c-1', anchor: 'global', anchor_label: 'global', position: 'before', text: '# top', read_only: false };
const c2 = { id: 'c-2', anchor: 'subnet=0190a7d2-1111-7000-8000-00000000c0de', anchor_label: 'subnet:10.5.0.0_24', position: 'section', text: '# lan', read_only: false };
const c3 = { id: 'c-3', anchor: 'path:subnets/0/x', anchor_label: 'path:subnets/0/x', position: 'interior', text: '# inner', read_only: true };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		asked.push(u.pathname + u.search);
		const h = { headers: { ETag: '"d1"' } };
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, h);
		if (c.method === 'GET' && c.path === '/v1/comments') {
			const q = u.searchParams.get('q') ?? '';
			const comments = (later.length && Number(u.searchParams.get('offset')) > 0 ? later : [c1, c2, c3]).filter((x) => `${x.anchor_label} ${x.text}`.includes(q));
			return Response.json({ comments, page: { total: total || comments.length, offset: 0, limit: 25, next: '' } }, h);
		}
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
let asked: string[] = [];
let total = 0;
let later: (typeof c1)[] = [];
const lists = () => asked.filter((a) => /^\/v1\/comments(\?|$)/.test(a)).map((a) => Object.fromEntries(new URL(a, 'http://x').searchParams));
beforeEach(() => {
	clear();
	asked = [];
	total = 0;
	later = [];
	pg.url = new URL('http://x/config/comments');
	vi.mocked(goto).mockReset();
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(String(to), pg.url);
	});
});
afterEach(() => vi.unstubAllGlobals());

const row = (text: string) => screen.getByText(text).closest('tr') as HTMLElement;

it('lists the anchor label, position and text', async () => {
	mock(() => undefined);
	render(Page);
	expect(await screen.findByText('# top')).toBeInTheDocument();
	expect(screen.getByText('subnet:10.5.0.0_24')).toBeInTheDocument();
	expect(screen.queryByText('subnet=0190a7d2-1111-7000-8000-00000000c0de')).toBeNull();
	expect(screen.getByText('section')).toBeInTheDocument();
});

it('read-only comments show no actions', async () => {
	mock(() => undefined);
	render(Page);
	await screen.findByText('# inner');
	const r = within(row('# inner'));
	expect(r.queryByRole('button')).not.toBeInTheDocument();
	expect(within(row('# top')).getByRole('button', { name: 'Edit comment # top' })).toBeInTheDocument();
});

it('the filter asks the API, from offset 0, and replaces the history entry', async () => {
	mock(() => undefined);
	total = 60;
	pg.url = new URL('http://x/config/comments?offset=25');
	render(Page);
	await screen.findByText('# top');
	expect(lists()[0]).toEqual({ limit: '25', offset: '25' });
	total = 0;
	await fireEvent.input(screen.getByLabelText('Filter'), { target: { value: 'lan' } });
	await vi.waitFor(() => expect(screen.queryByText('# top')).not.toBeInTheDocument());
	expect(screen.getByText('# lan')).toBeInTheDocument();
	expect(lists().at(-1)).toEqual({ q: 'lan', limit: '25', offset: '0' });
	expect(goto).toHaveBeenLastCalledWith('/config/comments?q=lan', { reset: false, replaceState: true });
});

it('the address fills the filter; page 2 keeps it', async () => {
	mock(() => undefined);
	total = 60;
	pg.url = new URL('http://x/config/comments?q=top');
	render(Page);
	await screen.findByText('# top');
	expect((screen.getByLabelText('Filter') as HTMLInputElement).value).toBe('top');
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await vi.waitFor(() => expect(lists().at(-1)).toEqual({ q: 'top', limit: '25', offset: '25' }));
	pg.url = new URL('http://x/config/comments');
	await vi.waitFor(() => expect((screen.getByLabelText('Filter') as HTMLInputElement).value).toBe(''));
});

it('a write reads the page shown again', async () => {
	mock((c) => (c.method === 'DELETE' ? Response.json({ ...c1, ...written }) : undefined));
	render(Page);
	await screen.findByText('# top');
	await fireEvent.click(within(row('# top')).getByRole('button', { name: 'Delete comment # top' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(lists()).toHaveLength(2));
});

function queued(id: string) {
	batch.set([{ method: 'PATCH', path: `/v1/comments/${id}`, body: { text: '# queued' }, form: '/config/comments' }]);
	pg.url = new URL('http://x/config/comments?step=0');
}
const far = { id: 'c-9', anchor: 'global', anchor_label: 'global', position: 'before', text: '# far', read_only: false };

it('a queued edit of a comment that is not on the page reads it by id and shows it first, in edit', async () => {
	mock((c) => (c.path === '/v1/comments/c-9' ? Response.json(far) : undefined));
	total = 60;
	queued('c-9');
	render(Page);
	const text = (await screen.findByLabelText('Text')) as HTMLInputElement;
	expect(text.value).toBe('# queued');
	expect(screen.getAllByRole('row')[1]).toContainElement(text);
	expect(screen.queryByText(/not in the draft/)).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(goto).toHaveBeenLastCalledWith('/config/comments?step=0&offset=25', { reset: false });
});

it('a queued edit of a comment on the page does not read it by id', async () => {
	mock(() => undefined);
	queued('c-2');
	render(Page);
	const text = await screen.findByLabelText('Text');
	expect(screen.getAllByRole('row')[2]).toContainElement(text);
	expect(asked.some((a) => a.startsWith('/v1/comments/c-2'))).toBe(false);
});

it('a queued edit of a comment on the page stays, in edit, when its page is left', async () => {
	mock(() => undefined);
	total = 60;
	later = [far];
	queued('c-2');
	render(Page);
	await fireEvent.input(await screen.findByLabelText('Text'), { target: { value: '# typed' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await screen.findByText('# far');
	const text = screen.getByLabelText('Text');
	expect(text).toHaveValue('# typed');
	expect(screen.getAllByRole('row')[1]).toContainElement(text);
	expect(screen.getByRole('button', { name: 'Update step' })).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Prev' }));
	await screen.findByText('# top');
	expect(screen.getAllByText('subnet:10.5.0.0_24')).toHaveLength(1);
	expect(screen.getAllByRole('row')[2]).toContainElement(screen.getByLabelText('Text'));
});

it('a queued edit of a comment the draft does not have shows the form of its own', async () => {
	mock((c) => (c.path === '/v1/comments/c-9' ? Response.json({ title: 'not found' }, { status: 404 }) : undefined));
	queued('c-9');
	render(Page);
	expect(await screen.findByText(/not in the draft/)).toBeInTheDocument();
	expect((screen.getByLabelText('Text') as HTMLInputElement).value).toBe('# queued');
});

it('a comment edit sends PATCH with If-Match and only the text', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...c1, text: '# new', ...written }) : undefined));
	render(Page);
	await screen.findByText('# top');
	await fireEvent.click(within(row('# top')).getByRole('button', { name: 'Edit comment # top' }));
	await fireEvent.input(screen.getByLabelText('Text'), { target: { value: '# new' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe('/v1/comments/c-1');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ text: '# new' });
});

it('edit Add to batch queues the PATCH', async () => {
	mock(() => undefined);
	render(Page);
	await screen.findByText('# top');
	await fireEvent.click(within(row('# top')).getByRole('button', { name: 'Edit comment # top' }));
	await fireEvent.input(screen.getByLabelText('Text'), { target: { value: '# new' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0]).toMatchObject({ method: 'PATCH', path: '/v1/comments/c-1', body: { text: '# new' } });
});

it('edit 422 shows under the text field', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ title: 'invalid', errors: [{ path: 'text', message: 'must start with #' }] }, { status: 422 }) : undefined));
	render(Page);
	await screen.findByText('# top');
	await fireEvent.click(within(row('# top')).getByRole('button', { name: 'Edit comment # top' }));
	await fireEvent.input(screen.getByLabelText('Text'), { target: { value: 'bad' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('must start with #')).toBeInTheDocument();
});

it('delete confirms then DELETEs with If-Match', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json({ ...c1, ...written }) : undefined));
	render(Page);
	await screen.findByText('# top');
	await fireEvent.click(within(row('# top')).getByRole('button', { name: 'Delete comment # top' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
	const d = calls.find((c) => c.method === 'DELETE')!;
	expect(d.path).toBe('/v1/comments/c-1');
	expect(d.ifMatch).toBe('"d1"');
});

it('+ comment posts anchor, position and text', async () => {
	const calls = mock((c) => (c.method === 'POST' ? Response.json({ ...c1, ...written }) : undefined));
	render(Page);
	await screen.findByText('# top');
	await fireEvent.click(screen.getByRole('button', { name: '+ comment' }));
	await fireEvent.input(screen.getByLabelText('Anchor'), { target: { value: 'key=0190a7d2-2222-7000-8000-00000000c0de' } });
	await fireEvent.change(screen.getByLabelText('Position'), { target: { value: 'trailing' } });
	await fireEvent.input(screen.getByLabelText('Text'), { target: { value: '# k' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0]).toMatchObject({ method: 'POST', path: '/v1/comments', body: { anchor: 'key=0190a7d2-2222-7000-8000-00000000c0de', position: 'trailing', text: '# k' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
	const p = calls.find((c) => c.method === 'POST')!;
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ anchor: 'key=0190a7d2-2222-7000-8000-00000000c0de', position: 'trailing', text: '# k' });
});

it('+ comment 422 shows under the anchor field', async () => {
	mock((c) => (c.method === 'POST' ? Response.json({ title: 'invalid', errors: [{ path: 'anchor', message: 'unknown anchor' }] }, { status: 422 }) : undefined));
	render(Page);
	await screen.findByText('# top');
	await fireEvent.click(screen.getByRole('button', { name: '+ comment' }));
	await fireEvent.input(screen.getByLabelText('Anchor'), { target: { value: 'zzz' } });
	await fireEvent.input(screen.getByLabelText('Text'), { target: { value: '# k' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('unknown anchor')).toBeInTheDocument();
});

it('the add form opens below the list and Cancel closes it, as on Global settings', async () => {
	mock(() => undefined);
	render(Page);
	await screen.findByText('# top');
	const add = screen.getByRole('button', { name: '+ comment' });
	expect(screen.getByRole('table').compareDocumentPosition(add) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	await fireEvent.click(add);
	expect(screen.queryByRole('button', { name: '+ comment' })).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(screen.queryByLabelText('Anchor')).toBeNull();
	expect(screen.getByRole('button', { name: '+ comment' })).toBeVisible();
});

it('a queued comment that could not be read by id says so and is tried again after the next read', async () => {
	let reads = 0;
	mock((c) => (c.path === '/v1/comments/c-9' ? (++reads === 1 ? Response.json({ title: 'Read broke' }, { status: 500 }) : Response.json(far)) : undefined));
	total = 60;
	queued('c-9');
	render(Page);
	expect(await screen.findByText('Read broke')).toBeInTheDocument();
	expect(screen.queryByText(/not in the draft/)).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(await screen.findByLabelText('Text')).toHaveValue('# queued');
	expect(screen.queryByText('Read broke')).toBeNull();
});
