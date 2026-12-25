import createClient, { defaultPathSerializer } from 'openapi-fetch';
import type { paths } from './schema';

export const api = createClient<paths>({
	baseUrl: (globalThis.location?.origin ?? '') + '/api', // absolute so Request() also works under jsdom
	credentials: 'same-origin',
	// `=` is legal in a path segment; entity ids (`<kind>=<uuid>`) stay readable in logs and the network tab.
	pathSerializer: (path, params) => defaultPathSerializer(path, params).replaceAll('%3D', '='),
	// Looked up per call so tests can mock it. Ruling (#132): a GET that gets no answer is a response of
	// status 0 for every caller; other methods keep throwing (the deploy page says "may or may not have run").
	fetch: async (req) => (req.method === 'GET' ? await globalThis.fetch(req).catch(() => Response.error()) : globalThis.fetch(req))
});

export type Problem = {
	status: number;
	title?: string;
	detail?: string;
	/** deployment_unresolved only: the deployment that waits for an answer */
	operation?: string;
	errors?: { path?: string; code: string; message: string }[];
	findings?: { id?: string; check: string; subject: string; severity?: string; message: string; step?: number }[];
};

/** What a write that got no answer shows. */
export const noAnswer: Problem = { status: 0, title: 'No answer from the API; the change may or may not have been saved. Reload and check.' };
/** What a read that got no answer shows. */
export const noRead: Problem = { status: 0, title: 'No answer from the API; check the connection and reload.' };

/** problemOf turns a non-2xx response and its parsed body into a Problem; null for 2xx. */
export function problemOf(res: Response, body: unknown): Problem | null {
	if (res.status >= 200 && res.status < 300) return null;
	const b = (body && typeof body === 'object' ? body : {}) as Partial<Problem>;
	if (res.status === 0 && !b.title) return { ...noRead };
	return { ...b, status: res.status };
}

/** answered turns a request that threw (no answer) into an answer of status 0 whose error is `lost`, so callers show it like any other problem. */
export function answered<T extends { response: Response }>(p: Promise<T>, lost: Problem = noAnswer): Promise<T> {
	return p.catch(() => ({ data: undefined, error: lost, response: Response.error() }) as unknown as T);
}
