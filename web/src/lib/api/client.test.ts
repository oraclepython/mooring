import { afterEach, describe, expect, it, vi } from 'vitest';
import { answered, api, noAnswer, noRead, problemOf } from './client';

describe('problemOf', () => {
	it('returns null for 2xx', () => {
		expect(problemOf(new Response('{}', { status: 200 }), {})).toBeNull();
	});
	it('parses a 422 problem with errors[0].path', () => {
		const body = {
			title: 'Validation failed',
			errors: [{ path: 'hosts[0].mac', code: 'invalid', message: 'bad mac' }]
		};
		const p = problemOf(new Response(JSON.stringify(body), { status: 422 }), body);
		expect(p?.status).toBe(422);
		expect(p?.errors?.[0].path).toBe('hosts[0].mac');
	});
	it('gives status 412', () => {
		const p = problemOf(new Response('{}', { status: 412 }), { title: 'Precondition failed' });
		expect(p?.status).toBe(412);
		expect(p?.title).toBe('Precondition failed');
	});
});

describe('answered', () => {
	it('answered turns a thrown request into a status 0 problem', async () => {
		const r = await answered(Promise.reject(new TypeError('x')) as Promise<{ response: Response; error?: unknown }>);
		expect(problemOf(r.response, r.error)).toEqual(noAnswer);
		const ok = { response: new Response('{}'), data: 1 };
		expect(await answered(Promise.resolve(ok))).toBe(ok);
	});
});

describe('a request without an answer', () => {
	afterEach(() => vi.unstubAllGlobals());
	it('a GET without an answer is a problem of status 0', async () => {
		vi.stubGlobal('fetch', () => Promise.reject(new TypeError('offline')));
		const r = await api.GET('/v1/draft');
		expect(problemOf(r.response, r.error)).toEqual(noRead);
	});
	it('a write without an answer still throws', async () => {
		vi.stubGlobal('fetch', () => Promise.reject(new TypeError('offline')));
		await expect(api.POST('/v1/draft/validate')).rejects.toThrow();
	});
});

describe('typed paths', () => {
	afterEach(() => vi.unstubAllGlobals());
	const urls = async (go: () => Promise<unknown>) => {
		const seen: string[] = [];
		vi.stubGlobal('fetch', async (req: Request) => (seen.push(req.url), Response.json({})));
		await go();
		return seen;
	};
	it('an entity id keeps its = in the path', async () => {
		const id = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8350';
		const [u] = await urls(() => api.GET('/v1/reservations/{id}', { params: { path: { id } } }));
		expect(u.endsWith(`/v1/reservations/${id}`)).toBe(true);
	});
	it('an option name with a slash still becomes %2F', async () => {
		const [u] = await urls(() => api.DELETE('/v1/global/options/{name}', { params: { path: { name: 'a/b' }, header: { 'If-Match': '"x"' } } }));
		expect(u.endsWith('/v1/global/options/a%2Fb')).toBe(true);
	});
});
