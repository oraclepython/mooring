import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../lib/testing';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
const params = vi.hoisted(() => ({ id: 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8320' }));
vi.mock('$app/state', () => ({ page: { params, url: new URL('http://x/keys') } }));
import List from './+page.svelte';
import New from './new/+page.svelte';
import Entity from './[id]/+page.svelte';
import { batch, clear, queue } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const KID = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
const NEWKID = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8321';
const ZID = 'zone=01a2421f-1f6d-7173-ac8f-e711a9bf8322';
const KP = `/v1/keys/${KID}`;
const key = { id: KID, name: 'ddns-key', algorithm: 'hmac-sha256', secret: '[REDACTED]', parent: 'global', comments: [] };
const zone = { id: ZID, name: 'example.test.', primary: ['192.0.2.53'], secondary: [], key: KID, key_name: 'ddns-key', parent: 'global', comments: [] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined, k: any = key) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		// openapi-fetch percent-encodes the "=" of an id in a path value; the server decodes it.
		const c = { method: req.method, path: decodeURIComponent(u.pathname), ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/keys') return Response.json({ keys: [k] }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/zones') return Response.json({ zones: [zone] }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === KP) return Response.json(k, { headers: { ETag: '"d1"' } });
		if (c.method === 'POST' && c.path === '/v1/ids') return Response.json({ id: NEWKID });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => {
	params.id = KID;
	clear();
	goto.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('list shows only keys, with create link and id links', async () => {
	mock(() => undefined);
	render(List);
	expect(await screen.findByRole('link', { name: 'ddns-key' })).toHaveAttribute('href', `/keys/${KID}`);
	expect(screen.getByRole('link', { name: '+ Key' })).toHaveAttribute('href', '/keys/new');
	expect(screen.queryByRole('link', { name: '+ Zone' })).not.toBeInTheDocument();
	expect(screen.queryByText('example.test.')).not.toBeInTheDocument();
	expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Keys');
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
	expect(p.path).toBe(KP);
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ algorithm: 'hmac-sha512' });
	expect('secret' in p.body).toBe(false);
});

it('renaming a key sends the name and shows the reference effects; the page stays', async () => {
	const effects = [{ subject: 'Zone(example.test.)', key: 'key', old: 'ddns-key', new: 'renamed', kind: 'reference' }];
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...key, name: 'renamed', ...written, effects }) : undefined));
	render(Entity);
	const name = (await screen.findByLabelText('Name')) as HTMLInputElement;
	expect(name.readOnly).toBe(false);
	await fireEvent.input(name, { target: { value: 'renamed' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe(KP);
	expect(p.body).toEqual({ name: 'renamed' });
	expect(await screen.findByText('Zone(example.test.)')).toBeInTheDocument();
	expect(screen.getByText(/key: ddns-key → renamed/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: 'renamed' })).toBeInTheDocument();
	expect(goto).not.toHaveBeenCalled();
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
	await checked();
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	await checked();
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: KP, body: { algorithm: 'hmac-sha1' }, form: `/keys/${KID}` },
		{ method: 'DELETE', path: KP }
	]);
});

it('an imported long-form algorithm is shown, not silently changed', async () => {
	mock(() => undefined, { ...key, algorithm: 'hmac-md5.sig-alg.reg.int' });
	render(Entity);
	const alg = (await screen.findByLabelText('Algorithm')) as HTMLSelectElement;
	expect(alg.value).toBe('hmac-md5.sig-alg.reg.int');
	expect(screen.getByRole('button', { name: 'Apply to draft' })).toBeDisabled();
});

it('create with a secret POSTs it with no id; no batch button', async () => {
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/keys' ? Response.json({ ...key, ...written }, { status: 201 }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ddns-key' } });
	await fireEvent.change(screen.getByLabelText('Algorithm'), { target: { value: 'hmac-sha256' } });
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeInTheDocument();
	await fireEvent.input(screen.getByLabelText('Secret'), { target: { value: 'dGVzdA==' } });
	expect(screen.queryByRole('button', { name: 'Add to batch' })).not.toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/keys/${KID}`));
	const p = calls.find((c) => c.method === 'POST' && c.path === '/v1/keys')!;
	expect(p.body).toEqual({ name: 'ddns-key', algorithm: 'hmac-sha256', secret: 'dGVzdA==' });
});

it('a new key page gets its id when it opens; Add to batch queues the create with it and opens the key', async () => {
	const calls = mock(() => undefined);
	render(New);
	await vi.waitFor(() => expect(calls.some((c) => c.path === '/v1/ids')).toBe(true));
	expect(calls.find((c) => c.path === '/v1/ids')!.body).toEqual({ kind: 'key' });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ddns-key' } });
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ form: '/keys/new', method: 'POST', path: '/v1/keys', body: { name: 'ddns-key', algorithm: 'hmac-sha256', id: NEWKID } }]);
	expect(goto).toHaveBeenCalledWith(`/keys/${NEWKID}`);
});

it('a key that exists only in the batch shows the batch-only state, with no Apply', async () => {
	params.id = NEWKID;
	queue({ form: '/keys/new', method: 'POST', path: '/v1/keys', body: { name: 'queued-key', algorithm: 'hmac-sha1', id: NEWKID } });
	mock((c) => (c.method === 'GET' && c.path === `/v1/keys/${NEWKID}` ? Response.json({ title: 'Not Found', status: 404 }, { status: 404 }) : undefined));
	render(Entity);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('queued-key');
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
	params.id = KID;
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
