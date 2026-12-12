import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../lib/testing';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
const params = vi.hoisted(() => ({ id: 'zone=01a2421f-1f6d-7173-ac8f-e711a9bf8330' }));
vi.mock('$app/state', () => ({ page: { params, url: new URL('http://x/zones') } }));
import List from './+page.svelte';
import New from './new/+page.svelte';
import Entity from './[id]/+page.svelte';
import { batch, clear, queue } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const ZID = 'zone=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const NEWZID = 'zone=01a2421f-1f6d-7173-ac8f-e711a9bf8331';
const K1 = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8332';
const K2 = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8333';
const ZP = `/v1/zones/${ZID}`;
const zone = { id: ZID, name: 'example.test.', primary: ['192.0.2.53'], secondary: ['192.0.2.54'], key: K1, key_name: 'ddns-key', parent: 'global', comments: [] };
const keys = [{ id: K1, name: 'ddns-key', algorithm: 'hmac-sha256', secret: '[REDACTED]' }, { id: K2, name: 'other-key', algorithm: 'hmac-sha1', secret: '[REDACTED]' }];
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		// openapi-fetch percent-encodes the "=" of an id in a path value; the server decodes it.
		const c = { method: req.method, path: decodeURIComponent(u.pathname), ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/zones') return Response.json({ zones: [zone] }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/keys') return Response.json({ keys }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === ZP) return Response.json(zone, { headers: { ETag: '"d1"' } });
		if (c.method === 'POST' && c.path === '/v1/ids') return Response.json({ id: NEWZID });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => {
	params.id = ZID;
	clear();
	goto.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('list shows only zones, with create link and id links', async () => {
	mock(() => undefined);
	render(List);
	expect(await screen.findByRole('link', { name: 'example.test.' })).toHaveAttribute('href', `/zones/${ZID}`);
	expect(screen.getByRole('link', { name: '+ Zone' })).toHaveAttribute('href', '/zones/new');
	expect(screen.queryByRole('link', { name: '+ Key' })).not.toBeInTheDocument();
	expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Zones');
});

it('shows the fields and a key select from GET /v1/keys: value the key id, label the name', async () => {
	mock(() => undefined);
	render(Entity);
	expect(((await screen.findByLabelText('Primary')) as HTMLInputElement).value).toBe('192.0.2.53');
	expect((screen.getByLabelText('Secondary') as HTMLInputElement).value).toBe('192.0.2.54');
	const sel = screen.getByLabelText('Key') as HTMLSelectElement;
	await vi.waitFor(() => expect([...sel.options].map((o) => [o.value, o.textContent])).toEqual([['', '(none)'], [K1, 'ddns-key'], [K2, 'other-key']]));
	expect(sel.value).toBe(K1);
	expect(document.body.innerHTML).not.toContain('REDACTED');
});

it('a zone whose key is not declared shows the name it holds, with a note', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const h = { headers: { ETag: '"d1"' } };
		if (u.pathname === '/v1/keys') return Response.json({ keys }, h);
		return Response.json({ ...zone, key: null, key_name: 'ghost' }, h);
	});
	render(Entity);
	expect(await screen.findByText('ghost')).toBeInTheDocument();
	expect(screen.getByText(/not declared/)).toBeInTheDocument();
	expect((screen.getByLabelText('Key') as HTMLSelectElement).value).toBe('');
	expect(screen.getByRole('button', { name: 'Apply to draft' })).toBeDisabled();
});

it('PATCH sends only changed fields; the key select sends the key id, none sends null', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...zone, ...written }) : undefined));
	render(Entity);
	await screen.findByLabelText('Primary');
	await vi.waitFor(() => expect((screen.getByLabelText('Key') as HTMLSelectElement).options.length).toBe(3));
	await fireEvent.input(screen.getByLabelText('Primary'), { target: { value: '192.0.2.53, 192.0.2.55' } });
	await fireEvent.change(screen.getByLabelText('Key'), { target: { value: K2 } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe(ZP);
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ primary: ['192.0.2.53', '192.0.2.55'], key: K2 });
	await fireEvent.change(screen.getByLabelText('Key'), { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.filter((c) => c.method === 'PATCH').length).toBe(2));
	expect(calls.filter((c) => c.method === 'PATCH')[1].body).toEqual({ key: null });
});

it('Add to batch and Add delete to batch queue the same ops', async () => {
	mock(() => undefined);
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Secondary'), { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	await checked();
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: ZP, body: { secondary: [] }, form: `/zones/${ZID}` },
		{ method: 'DELETE', path: ZP }
	]);
});

it('create POSTs the filled fields and the key id, no zone id, and goes to the zone', async () => {
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/zones' ? Response.json({ ...zone, ...written }, { status: 201 }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'example.test.' } });
	await fireEvent.input(screen.getByLabelText('Primary'), { target: { value: '192.0.2.53' } });
	await vi.waitFor(() => expect((screen.getByLabelText('Key') as HTMLSelectElement).options.length).toBe(3));
	await fireEvent.change(screen.getByLabelText('Key'), { target: { value: K1 } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/zones/${ZID}`));
	const p = calls.find((c) => c.method === 'POST' && c.path === '/v1/zones')!;
	expect(p.body).toEqual({ name: 'example.test.', primary: ['192.0.2.53'], key: K1 });
});

it('a new zone page gets its id when it opens; Add to batch queues the create with it and opens the zone', async () => {
	const calls = mock(() => undefined);
	render(New);
	await vi.waitFor(() => expect(calls.some((c) => c.path === '/v1/ids')).toBe(true));
	expect(calls.find((c) => c.path === '/v1/ids')!.body).toEqual({ kind: 'zone' });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'example.test.' } });
	await fireEvent.input(screen.getByLabelText('Primary'), { target: { value: '192.0.2.53' } });
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ form: '/zones/new', method: 'POST', path: '/v1/zones', body: { name: 'example.test.', primary: ['192.0.2.53'], id: NEWZID } }]);
	expect(goto).toHaveBeenCalledWith(`/zones/${NEWZID}`);
});

it('a zone that exists only in the batch shows the batch-only state, with no Apply', async () => {
	params.id = NEWZID;
	queue({ form: '/zones/new', method: 'POST', path: '/v1/zones', body: { name: 'queued.test.', primary: ['192.0.2.9'], id: NEWZID } });
	mock((c) => (c.method === 'GET' && c.path === `/v1/zones/${NEWZID}` ? Response.json({ title: 'Not Found', status: 404 }, { status: 404 }) : undefined));
	render(Entity);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('queued.test.');
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
});

it('delete asks first, then goes to the zones page', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json(written) : undefined));
	render(Entity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/zones'));
	expect(calls.find((c) => c.method === 'DELETE')!.path).toBe(ZP);
});

it('a 422 on key shows under the Key field', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ title: 'bad', status: 422, errors: [{ path: 'key', message: 'S-ref-key: no such key' }] }, { status: 422 }) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Primary'), { target: { value: '192.0.2.1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('S-ref-key: no such key')).toBeInTheDocument();
});
