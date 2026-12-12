import createClient from 'openapi-fetch';
import type { paths } from './schema';

export const api = createClient<paths>({
	baseUrl: (globalThis.location?.origin ?? '') + '/api', // absolute so Request() also works under jsdom
	credentials: 'same-origin',
	fetch: (req) => globalThis.fetch(req) // looked up per call so tests can mock it
});

export type Problem = {
	status: number;
	title?: string;
	detail?: string;
	errors?: { path?: string; code: string; message: string }[];
	findings?: { id?: string; check: string; subject: string; severity?: string; message: string }[];
};

/** problemOf turns a non-2xx response and its parsed body into a Problem; null for 2xx. */
export function problemOf(res: Response, body: unknown): Problem | null {
	if (res.status >= 200 && res.status < 300) return null;
	const b = (body && typeof body === 'object' ? body : {}) as Partial<Problem>;
	return { ...b, status: res.status };
}
