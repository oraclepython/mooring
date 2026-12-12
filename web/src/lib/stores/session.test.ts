import { get } from 'svelte/store';
import { expect, it, vi } from 'vitest';
import { api } from '../api/client';
import { draft } from './draft';
import { installAuthGuard, safeNext } from './session';

it.each(['/\t/evil.com', '/\n/evil.com', '//evil.com', 'https://evil.com', '/\\evil.com', '/\r/evil.com'])('safeNext rejects %j', (n) => {
	expect(safeNext(n)).toBe('/');
});
it('safeNext keeps a same-origin path with query', () => {
	expect(safeNext('/global?x=1')).toBe('/global?x=1');
	expect(safeNext('/a#b')).toBe('/a#b');
	expect(safeNext(null)).toBe('/');
});

it('a successful DELETE /v1/draft refreshes the draft store', async () => {
	let changes = 3;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft' && req.method === 'DELETE') {
			changes = 0;
			return new Response(null, { status: 204 });
		}
		if (u.pathname === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: Array(changes).fill({}), effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h"' } });
		return new Response(null, { status: 500 });
	});
	installAuthGuard();
	draft.set({ changes: 3, warnings: 0 });
	await api.DELETE('/v1/draft', { params: { header: { 'If-Match': '"h"' } } });
	await vi.waitFor(() => expect(get(draft).changes).toBe(0));
});
