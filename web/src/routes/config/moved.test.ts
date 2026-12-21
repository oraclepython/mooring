// Cases carried over from the old /keys, /zones and /option-defs page tests, on the /config routes.
import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { checked } from '../../lib/testing';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', async () => await import('../../lib/testing-page.svelte'));
import { page as pg } from '../../lib/testing-page.svelte';
import { batch, clear, queue } from '../../lib/stores/batch';
import KeyPage from './keys/[id]/[tab]/+page.svelte';
import KeyNew from './keys/new/+page.svelte';
import ZonePage from './zones/[id]/[tab]/+page.svelte';
import DefPage from './option-defs/[id]/[tab]/+page.svelte';
import SpacePage from './option-spaces/[id]/[tab]/+page.svelte';

const K = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
const NEWK = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8321';
const Z = 'zone=01a2421f-1f6d-7173-ac8f-e711a9bf8322';
const D = 'option-def=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const S = 'option-space=01a2421f-1f6d-7173-ac8f-e711a9bf8340';
const key = { id: K, name: 'ddns-key', algorithm: 'hmac-sha256', secret: '[REDACTED]', parent: 'global', comments: [] };
const zone = { id: Z, name: 'example.test.', primary: ['192.0.2.53'], secondary: [], key: null, parent: 'global', comments: [] };
type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(have: Record<string, unknown>) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: decodeURIComponent(u.pathname), ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: c.body.step, warnings: [] });
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'POST' && c.path === '/v1/ids') return Response.json({ id: NEWK });
		if (c.method === 'DELETE') return Response.json({ etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] });
		if (c.method === 'GET' && c.path in have) return Response.json(have[c.path], { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && (c.path.startsWith('/v1/keys/') || c.path.startsWith('/v1/zones/') || c.path.startsWith('/v1/option-'))) return Response.json({ title: 'Not Found', status: 404 }, { status: 404 });
		if (c.method === 'GET' && (c.path === '/v1/keys' || c.path === '/v1/option-spaces')) return Response.json({ keys: [], option_spaces: [] });
		return new Response(null, { status: 500 });
	});
	return calls;
}
const at = (id: string, tab = 'general') => {
	pg.params = { id, tab };
	pg.url = new URL(`http://x/config/x/${id}/${tab}`);
};
beforeEach(() => {
	clear();
	goto.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('Add to batch queues a secretless key PATCH with the new form path, and the delete', async () => {
	mock({ [`/v1/keys/${K}`]: key });
	at(K);
	render(KeyPage);
	await fireEvent.change(await screen.findByLabelText('Algorithm'), { target: { value: 'hmac-sha1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	await fireEvent.click(screen.getByRole('button', { name: 'Add delete to batch' }));
	await checked();
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: `/v1/keys/${K}`, body: { algorithm: 'hmac-sha1' }, form: `/config/keys/${K}/general` },
		{ method: 'DELETE', path: `/v1/keys/${K}` }
	]);
});

it('typing a key secret still offers Add to batch, with the memory-only hint', async () => {
	mock({ [`/v1/keys/${K}`]: key });
	at(K);
	render(KeyPage);
	await fireEvent.input(await screen.findByLabelText('Secret'), { target: { value: 'dGVzdA==' } });
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled();
	expect(screen.getByText(/kept in this tab's memory only/)).toBeVisible();
});

it('a new key page gets its id; Add to batch queues the create and opens the key page', async () => {
	const calls = mock({});
	pg.params = {};
	pg.url = new URL('http://x/config/keys/new');
	render(KeyNew);
	await vi.waitFor(() => expect(calls.some((c) => c.path === '/v1/ids')).toBe(true));
	expect(calls.find((c) => c.path === '/v1/ids')!.body).toEqual({ kind: 'key' });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ddns-key' } });
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ form: '/config/keys/new', method: 'POST', path: '/v1/keys', body: { name: 'ddns-key', algorithm: 'hmac-sha256', id: NEWK } }]);
	expect(goto).toHaveBeenCalledWith(`/config/keys/${NEWK}/general`);
});

it('delete asks first, then goes back to the list', async () => {
	const calls = mock({ [`/v1/keys/${K}`]: key, [`/v1/zones/${Z}`]: zone });
	at(K);
	render(KeyPage);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/config/keys'));
	expect(calls.find((c) => c.method === 'DELETE')!.ifMatch).toBe('"d1"');
});

it('a zone delete goes back to the zones list', async () => {
	mock({ [`/v1/zones/${Z}`]: zone });
	at(Z);
	render(ZonePage);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/config/zones'));
});

it('a 422 on a key shows under its field', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'PATCH') return Response.json({ title: 'bad', status: 422, errors: [{ path: 'algorithm', message: 'unknown algorithm' }] }, { status: 422 });
		if (p === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json(key);
	});
	at(K);
	render(KeyPage);
	await fireEvent.change(await screen.findByLabelText('Algorithm'), { target: { value: 'hmac-sha1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('unknown algorithm')).toBeInTheDocument();
});

it('entities that exist only in the batch show the batch-only state, with no Apply', async () => {
	mock({});
	const cases: [any, string, string, Record<string, unknown>, string, string][] = [
		[KeyPage, NEWK, '/v1/keys', { name: 'queued-key', algorithm: 'hmac-sha1' }, 'queued-key', '/config/keys/new'],
		[ZonePage, Z, '/v1/zones', { name: 'q.test.', primary: ['192.0.2.1'] }, 'q.test.', '/config/zones/new'],
		[DefPage, D, '/v1/option-definitions', { space: 'dhcp', name: 'vendor', code: 200, format: 'text' }, 'dhcp.vendor', '/config/option-defs/new'],
		[SpacePage, S, '/v1/option-spaces', { name: 'site', code_width: 1, length_width: 1 }, 'site', '/config/option-spaces/new']
	];
	for (const [Comp, id, path, body, heading, form] of cases) {
		clear();
		queue({ form, method: 'POST', path, body: { ...body, id } });
		at(id);
		const { unmount } = render(Comp);
		expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
		expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(heading);
		expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
		unmount();
	}
});
