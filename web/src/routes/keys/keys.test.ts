import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => ({ page: { params: { name: 'ddns-key' }, url: new URL('http://x/keys/ddns-key') } }));
import List from './+page.svelte';
import New from './new/+page.svelte';
import Entity from './[name]/+page.svelte';
import { batch, clear } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const key = { name: 'ddns-key', algorithm: 'hmac-sha256', secret: '[REDACTED]', parent: 'global', comments: [] };
const zone = { name: 'example.test.', primary: ['192.0.2.53'], secondary: [], key: 'ddns-key', parent: 'global', comments: [] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined, k: any = key) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/keys') return Response.json({ keys: [k] }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/zones') return Response.json({ zones: [zone] }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/keys/ddns-key') return Response.json(k, { headers: { ETag: '"d1"' } });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => {
	clear();
	goto.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('list shows both tables with create links and an encoded zone link', async () => {
	mock(() => undefined);
	render(List);
	expect(await screen.findByRole('link', { name: 'ddns-key' })).toHaveAttribute('href', '/keys/ddns-key');
	expect(await screen.findByRole('link', { name: 'example.test.' })).toHaveAttribute('href', '/zones/example.test.');
	expect(screen.getByRole('link', { name: '+ Key' })).toHaveAttribute('href', '/keys/new');
	expect(screen.getByRole('link', { name: '+ Zone' })).toHaveAttribute('href', '/zones/new');
	expect(screen.queryByText('[REDACTED]')).not.toBeInTheDocument();
});

it('the secret input is never filled from the GET answer', async () => {
	mock(() => undefined);
	render(Entity);
	const secret = (await screen.findByLabelText('Secret')) as HTMLInputElement;
	expect(secret.type).toBe('password');
	expect(secret.autocomplete).toBe('new-password');
	expect(secret.value).toBe('');
	expect(secret.placeholder).toBe('unchanged — type to replace');
	expect(document.body.innerHTML).not.toContain('REDACTED');
});

it('editing the algorithm only sends no secret', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...key, algorithm: 'hmac-sha512', ...written }) : undefined));
	render(Entity);
	const alg = await screen.findByLabelText('Algorithm');
	await fireEvent.change(alg, { target: { value: 'hmac-sha512' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe('/v1/keys/ddns-key');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ algorithm: 'hmac-sha512' });
	expect('secret' in p.body).toBe(false);
});

it('typing a secret sends it, and Add to batch is withheld then', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...key, ...written }) : undefined));
	render(Entity);
	const secret = (await screen.findByLabelText('Secret')) as HTMLInputElement;
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeInTheDocument();
	await fireEvent.input(secret, { target: { value: 'dGVzdA==' } });
	expect(screen.queryByRole('button', { name: 'Add to batch' })).not.toBeInTheDocument();
	expect(screen.getByText('Apply to draft only — secrets are not stored in the batch queue')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ secret: 'dGVzdA==' });
	await vi.waitFor(() => expect(((screen.getByLabelText('Secret')) as HTMLInputElement).value).toBe(''));
	expect(get(batch)).toEqual([]);
});

it('Add to batch queues a secretless PATCH and the delete', async () => {
	mock(() => undefined);
	render(Entity);
	await fireEvent.change(await screen.findByLabelText('Algorithm'), { target: { value: 'hmac-sha1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: '/v1/keys/ddns-key', body: { algorithm: 'hmac-sha1' }, form: '/keys/ddns-key' },
		{ method: 'DELETE', path: '/v1/keys/ddns-key' }
	]);
});

it('an imported long-form algorithm is shown, not silently changed', async () => {
	mock(() => undefined, { ...key, algorithm: 'hmac-md5.sig-alg.reg.int' });
	render(Entity);
	const alg = (await screen.findByLabelText('Algorithm')) as HTMLSelectElement;
	expect(alg.value).toBe('hmac-md5.sig-alg.reg.int');
	expect(screen.getByRole('button', { name: 'Apply to draft' })).toBeDisabled();
});

it('create with a secret POSTs it; no batch button', async () => {
	const calls = mock((c) => (c.method === 'POST' ? Response.json({ ...key, ...written }, { status: 201 }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ddns-key' } });
	await fireEvent.change(screen.getByLabelText('Algorithm'), { target: { value: 'hmac-sha256' } });
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeInTheDocument();
	await fireEvent.input(screen.getByLabelText('Secret'), { target: { value: 'dGVzdA==' } });
	expect(screen.queryByRole('button', { name: 'Add to batch' })).not.toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/keys/ddns-key'));
	const p = calls.find((c) => c.method === 'POST')!;
	expect(p.path).toBe('/v1/keys');
	expect(p.body).toEqual({ name: 'ddns-key', algorithm: 'hmac-sha256', secret: 'dGVzdA==' });
});

it('delete asks first, then goes back to the list', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json(written) : undefined));
	render(Entity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/keys'));
	expect(calls.find((c) => c.method === 'DELETE')!.ifMatch).toBe('"d1"');
});

it('a 422 shows under its field', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ title: 'bad', status: 422, errors: [{ path: 'algorithm', message: 'unknown algorithm' }] }, { status: 422 }) : undefined));
	render(Entity);
	await fireEvent.change(await screen.findByLabelText('Algorithm'), { target: { value: 'hmac-sha1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('unknown algorithm')).toBeInTheDocument();
});
