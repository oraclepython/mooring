import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { batch, clear, queue } from './stores/batch';
import { candidate, stage, stepErrors } from './stage';
import { forgetSecrets, heldRefs, secretLost } from './stores/secrets';

beforeEach(() => clear());
afterEach(() => vi.unstubAllGlobals());

const sub = (body: unknown = { a: 1 }) => ({ method: 'PUT', path: '/v1/profile/subnets/s1', body }) as const;

it('candidate appends by default', () => {
	const ops = [sub()];
	const o = { method: 'POST', path: '/v1/x' } as const;
	const c = candidate([...ops], o);
	expect(c).toEqual({ operations: [...ops, o], step: 1, replaces: -1 });
});
it('candidate: at replaces in place', () => {
	const o = { method: 'POST', path: '/v1/x' } as const;
	const c = candidate([sub(), sub()], o, 0);
	expect(c.replaces).toBe(0);
	expect(c.step).toBe(0);
	expect(c.operations[0]).toEqual(o);
	expect(c.operations).toHaveLength(2);
});
it('candidate: profile PUT on the same path replaces the queued one', () => {
	const other = { method: 'POST', path: '/v1/x' } as const;
	const c = candidate([other, sub()], sub({ a: 2 }));
	expect(c.replaces).toBe(1);
	expect(c.step).toBe(1);
	expect(c.operations[1].body).toEqual({ a: 2 });
});
it('candidate: pool PATCH merges, keeping options and replacing ranges', () => {
	const q = { method: 'PATCH', path: '/v1/pools/p1', body: { options: [1], ranges: [{ low: 'a', high: 'b' }] } } as const;
	const c = candidate([q], { method: 'PATCH', path: '/v1/pools/p1', body: { ranges: [{ low: 'c', high: 'd' }] } });
	expect(c.replaces).toBe(0);
	expect(c.operations[0].body).toEqual({ options: [1], ranges: [{ low: 'c', high: 'd' }] });
});
it('candidate: other method or path appends', () => {
	const q = { method: 'PATCH', path: '/v1/pools/p1', body: {} } as const;
	expect(candidate([q], { method: 'PATCH', path: '/v1/pools/p2', body: {} }).replaces).toBe(-1);
	expect(candidate([q], { method: 'PUT', path: '/v1/pools/p1', body: {} }).replaces).toBe(-1);
	expect(candidate([sub()], { method: 'PUT', path: '/v1/profile/subnets/s2', body: {} }).replaces).toBe(-1);
});

type Seen = { body?: { operations: Record<string, unknown>[]; step: number }; ifMatch?: string | null };
function mock(check: () => Response, seen: Seen = {}, etag: string | null = '"d1"') {
	vi.stubGlobal('fetch', async (req: Request) => {
		const key = `${req.method} ${new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname}`;
		if (key === 'GET /v1/draft') return Response.json({}, { headers: etag ? { ETag: etag } : {} });
		if (key === 'POST /v1/draft/batch/check') {
			seen.body = await req.json();
			seen.ifMatch = req.headers.get('If-Match');
			return check();
		}
		return new Response(null, { status: 500 });
	});
}

it('stage: 200 queues the op with form; request has no form and the right step', async () => {
	const seen: Seen = {};
	mock(() => Response.json({ step: 1, warnings: [] }), seen);
	queue({ method: 'POST', path: '/v1/a' });
	const r = await stage({ method: 'POST', path: '/v1/b', body: { n: 1 }, form: '/b/new' });
	expect(r).toEqual({ ok: true, warnings: [] });
	expect(get(batch)[1]).toEqual({ method: 'POST', path: '/v1/b', body: { n: 1 }, form: '/b/new' });
	expect(seen.body?.step).toBe(1);
	expect(seen.body?.operations.every((o) => !('form' in o))).toBe(true);
	expect(seen.ifMatch).toBe('"d1"');
});
it('stage: at replaces in place on 200', async () => {
	mock(() => Response.json({ step: 0, warnings: [] }));
	queue({ method: 'POST', path: '/v1/a' });
	queue({ method: 'POST', path: '/v1/c' });
	await stage({ method: 'POST', path: '/v1/b', form: '/b' }, 0);
	expect(get(batch).map((o) => o.path)).toEqual(['/v1/b', '/v1/c']);
});
it('stage: 422 leaves the store alone and returns the problem', async () => {
	mock(() => Response.json({ status: 422, title: 'bad', errors: [{ path: 'operations[0]', code: 'x', message: 'm' }] }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } }));
	const r = await stage({ method: 'POST', path: '/v1/b' });
	expect(r.ok).toBe(false);
	if (!r.ok) {
		expect(r.problem.status).toBe(422);
		expect(r.problem.errors?.[0].message).toBe('m');
	}
	expect(get(batch)).toEqual([]);
});
it('stage: a drift warning is passed through', async () => {
	const w = { check: 'drift', subject: 's', message: 'drifted' };
	mock(() => Response.json({ step: 0, warnings: [w] }));
	const r = await stage({ method: 'POST', path: '/v1/b' });
	expect(r).toEqual({ ok: true, warnings: [w] });
});
it('stage: no ETag gives a status 0 problem and no request', async () => {
	mock(() => Response.json({ step: 0, warnings: [] }), {}, null);
	const r = await stage({ method: 'POST', path: '/v1/b' });
	expect(r).toEqual({ ok: false, problem: { status: 0, title: 'The draft ETag could not be read; reload the page' } });
	expect(get(batch)).toEqual([]);
});

it('stage: a given If-Match is used and GET /v1/draft is not called', async () => {
	const seen: Seen = {};
	let draftCalls = 0;
	mock(() => Response.json({ step: 0, warnings: [] }), seen);
	const inner = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'GET' && new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname === '/v1/draft') draftCalls++;
		return inner(req);
	});
	const r = await stage({ method: 'POST', path: '/v1/b' }, undefined, '"mine"');
	expect(r.ok).toBe(true);
	expect(seen.ifMatch).toBe('"mine"');
	expect(draftCalls).toBe(0);
});
it('stage: two calls on one profile path are serialised; the second replaces the first', async () => {
	const bodies: { operations: unknown[] }[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const key = `${req.method} ${new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname}`;
		if (key === 'GET /v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (key === 'POST /v1/draft/batch/check') {
			bodies.push(await req.json());
			await new Promise((r) => setTimeout(r, 30));
			return Response.json({ step: 0, warnings: [] });
		}
		return new Response(null, { status: 500 });
	});
	const a = stage({ method: 'PUT', path: '/v1/profile/subnets/X', body: { a: 1 } });
	const b = stage({ method: 'PUT', path: '/v1/profile/subnets/X', body: { a: 2 } });
	await Promise.all([a, b]);
	expect(get(batch)).toHaveLength(1);
	expect(get(batch)[0].body).toEqual({ a: 2 });
	expect(bodies).toHaveLength(2);
	expect(bodies[1].operations).toHaveLength(1);
});

it('stepErrors splits own and other', () => {
	const p = {
		status: 422,
		errors: [
			{ path: 'operations[2].ranges[0]', code: 'c', message: 'm1' },
			{ path: 'operations[2]', code: 'c', message: 'm2' },
			{ path: 'operations[0]', code: 'c', message: 'm3' },
			{ path: 'step', code: 'c', message: 'm4' },
			{ code: 'c', message: 'm5' }
		]
	};
	const r = stepErrors(p, 2);
	expect(r.own.map((e) => [e.path, e.message])).toEqual([
		['ranges[0]', 'm1'],
		['', 'm2'],
		['step', 'm4'],
		['', 'm5']
	]);
	expect(r.other).toEqual([{ n: 1, message: 'm3' }]);
});

it('a thrown check is a problem and queues nothing', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'GET') return Response.json({}, { headers: { ETag: '"d1"' } });
		throw new TypeError('Failed to fetch');
	});
	const r = await stage({ method: 'POST', path: '/v1/b' });
	expect(r).toEqual({ ok: false, problem: { status: 0, title: 'No answer from the API; nothing was queued. Try again.' } });
	expect(get(batch)).toEqual([]);
	mock(() => Response.json({ step: 0, warnings: [] }));
	expect((await stage({ method: 'POST', path: '/v1/b' })).ok).toBe(true);
});

const SECRET = 'ZXhhbXBsZS1vbmx5';
const keyOp = (name = 'k1', secret: string | undefined = SECRET) => ({ method: 'POST', path: '/v1/keys', body: { name, algorithm: 'hmac-sha256', ...(secret ? { secret } : {}) }, form: '/config/keys/new' }) as const;
const accept = (seen: Seen) => mock(() => Response.json({ step: 0, warnings: [] }), seen);

it('the check sends the secret; secretRef and form are never sent', async () => {
	const seen: Seen = {};
	accept(seen);
	expect((await stage({ ...keyOp() })).ok).toBe(true);
	expect(seen.body?.operations[0]).toEqual({ method: 'POST', path: '/v1/keys', body: { name: 'k1', algorithm: 'hmac-sha256', secret: SECRET } });
	// the second stage re-sends the held secret of the queued step
	await stage({ method: 'POST', path: '/v1/x' });
	expect(seen.body?.operations[0].body).toMatchObject({ secret: SECRET });
	expect(JSON.stringify(seen.body)).not.toContain('secretRef');
	expect(JSON.stringify(seen.body)).not.toContain('form');
});
it('after a reload the step is marked lost and nothing is sent', async () => {
	const seen: Seen = {};
	accept(seen);
	await stage({ ...keyOp() });
	forgetSecrets();
	seen.body = undefined;
	const r = await stage({ method: 'POST', path: '/v1/x' });
	expect(r.ok).toBe(false);
	if (!r.ok) expect(r.problem.title).toContain('Step 1 of the batch holds a key secret');
	expect(seen.body).toBeUndefined();
});
it('two lost steps can be repaired one after the other', async () => {
	const seen: Seen = {};
	accept(seen);
	await stage({ ...keyOp('a') });
	await stage({ ...keyOp('b', 'YjJiMmIyYjI') });
	forgetSecrets();
	const one = get(batch)[0];
	seen.body = undefined;
	const r = await stage({ ...keyOp('a', 'YzNjM2MzYzM'), form: one.form }, 0);
	expect(r.ok).toBe(true);
	expect(seen.body).toBeUndefined(); // no request: the other step is lost too
	expect(get(heldRefs).size).toBe(1);
	const two = get(batch)[1];
	const r2 = await stage({ ...keyOp('b', 'ZDRkNGQ0ZDQ'), form: two.form }, 1);
	expect(r2.ok).toBe(true);
	expect((seen as Seen).body?.operations.map((o) => (o.body as { secret: string }).secret)).toEqual(['YzNjM2MzYzM', 'ZDRkNGQ0ZDQ']);
});
it('a lost step whose name also changed is refused while another is lost', async () => {
	const seen: Seen = {};
	accept(seen);
	await stage({ ...keyOp('a') });
	await stage({ ...keyOp('b', 'YjJiMmIyYjI') });
	forgetSecrets();
	seen.body = undefined;
	const r = await stage({ ...keyOp('a2', 'YzNjM2MzYzM') }, 0);
	expect(r.ok).toBe(false);
	expect(seen.body).toBeUndefined();
	expect(get(batch)[0].secretRef).toBeDefined();
});
it('a check that ends after the session did leaves the step without its secret', async () => {
	mock(() => {
		forgetSecrets();
		return Response.json({ step: 0, warnings: [] });
	});
	expect((await stage({ ...keyOp() })).ok).toBe(true);
	expect(get(batch)).toHaveLength(1);
	expect(get(heldRefs).size).toBe(0);
	expect(secretLost(get(batch)[0])).toBe(true);
});
