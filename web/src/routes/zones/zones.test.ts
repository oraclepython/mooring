import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => ({ page: { params: { name: 'example.test.' }, url: new URL('http://x/zones/example.test.') } }));
import New from './new/+page.svelte';
import Entity from './[name]/+page.svelte';
import { batch, clear } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const zone = { name: 'example.test.', primary: ['192.0.2.53'], secondary: ['192.0.2.54'], key: 'ddns-key', parent: 'global', comments: [] };
const keys = [{ name: 'ddns-key', algorithm: 'hmac-sha256', secret: '[REDACTED]' }, { name: 'other-key', algorithm: 'hmac-sha1', secret: '[REDACTED]' }];
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/keys') return Response.json({ keys }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/zones/example.test.') return Response.json(zone, { headers: { ETag: '"d1"' } });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => {
	clear();
	goto.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('shows the fields and a key list from GET /v1/keys', async () => {
	mock(() => undefined);
	render(Entity);
	expect(((await screen.findByLabelText('Primary')) as HTMLInputElement).value).toBe('192.0.2.53');
	expect((screen.getByLabelText('Secondary') as HTMLInputElement).value).toBe('192.0.2.54');
	const sel = screen.getByLabelText('Key') as HTMLInputElement;
	await vi.waitFor(() => expect([...document.querySelectorAll('#z-keys option')].map((o) => (o as HTMLOptionElement).value)).toEqual(['ddns-key', 'other-key']));
	expect(sel.value).toBe('ddns-key');
	expect(document.body.innerHTML).not.toContain('REDACTED');
});

it('PATCH sends only changed fields; key none sends null', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...zone, ...written }) : undefined));
	render(Entity);
	await screen.findByLabelText('Primary');
	await vi.waitFor(() => expect(document.querySelectorAll('#z-keys option').length).toBe(2));
	await fireEvent.input(screen.getByLabelText('Primary'), { target: { value: '192.0.2.53, 192.0.2.55' } });
	await fireEvent.input(screen.getByLabelText('Key'), { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe('/v1/zones/example.test.');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ primary: ['192.0.2.53', '192.0.2.55'], key: null });
});

it('Add to batch and Add delete to batch queue the same ops', async () => {
	mock(() => undefined);
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Secondary'), { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: '/v1/zones/example.test.', body: { secondary: [] }, form: '/zones/example.test.' },
		{ method: 'DELETE', path: '/v1/zones/example.test.' }
	]);
});

it('create POSTs the filled fields and goes to the zone', async () => {
	const calls = mock((c) => (c.method === 'POST' ? Response.json({ ...zone, ...written }, { status: 201 }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'example.test.' } });
	await fireEvent.input(screen.getByLabelText('Primary'), { target: { value: '192.0.2.53' } });
	await vi.waitFor(() => expect(document.querySelectorAll('#z-keys option').length).toBe(2));
	await fireEvent.input(screen.getByLabelText('Key'), { target: { value: 'ddns-key' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/zones/example.test.'));
	const p = calls.find((c) => c.method === 'POST')!;
	expect(p.path).toBe('/v1/zones');
	expect(p.body).toEqual({ name: 'example.test.', primary: ['192.0.2.53'], key: 'ddns-key' });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)[0]).toMatchObject({ method: 'POST', path: '/v1/zones' });
});

it('delete asks first, then goes to the keys page', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json(written) : undefined));
	render(Entity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/keys'));
	expect(calls.find((c) => c.method === 'DELETE')!.path).toBe('/v1/zones/example.test.');
});

it('a 422 on key shows under the Key field', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ title: 'bad', status: 422, errors: [{ path: 'key', message: 'S-ref-key: no such key' }] }, { status: 422 }) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Primary'), { target: { value: '192.0.2.1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('S-ref-key: no such key')).toBeInTheDocument();
});
