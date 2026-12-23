import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../../lib/testing';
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
		const h = { headers: { ETag: '"d1"' } };
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, h);
		if (c.method === 'GET' && c.path === '/v1/comments') return Response.json({ comments: [c1, c2, c3] }, h);
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => clear());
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

it('filter narrows by anchor and text', async () => {
	mock(() => undefined);
	render(Page);
	await screen.findByText('# top');
	await fireEvent.input(screen.getByLabelText('Filter'), { target: { value: 'lan' } });
	expect(screen.queryByText('# top')).not.toBeInTheDocument();
	expect(screen.getByText('# lan')).toBeInTheDocument();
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
