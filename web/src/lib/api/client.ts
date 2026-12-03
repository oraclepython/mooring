import createClient from 'openapi-fetch';
import type { paths } from './schema';

export const api = createClient<paths>({ baseUrl: '', credentials: 'same-origin' });

export type Problem = {
	status: number;
	title?: string;
	errors?: { path?: string; code: string; message: string }[];
	findings?: { check: string; subject: string; message: string }[];
};

/** problemOf turns a non-2xx response and its parsed body into a Problem; null for 2xx. */
export function problemOf(res: Response, body: unknown): Problem | null {
	if (res.status >= 200 && res.status < 300) return null;
	const b = (body && typeof body === 'object' ? body : {}) as Partial<Problem>;
	return { ...b, status: res.status };
}
