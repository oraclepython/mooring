import { answered, api, noAnswer, noRead } from './client';

type Result = { data?: unknown; response: Response; error?: unknown };
type Init = { body?: unknown; etag?: string };

// The generated client is typed by literal paths; the shared entity page builds its paths from a
// collection name, so this is the one place the client is called untyped.
const untyped = api as unknown as Record<string, (path: string, init: unknown) => Promise<Result>>;

/** entityCall sends `method` to `path` (relative to /api, e.g. `/v1/groups/<id>`) with an optional body and If-Match ETag. */
export function entityCall(method: 'GET' | 'PATCH' | 'PUT' | 'POST' | 'DELETE', path: string, init: Init = {}): Promise<Result> {
	return answered(untyped[method](path, {
		...(init.etag ? { params: { header: { 'If-Match': init.etag } } } : {}),
		...(init.body !== undefined ? { body: init.body } : {})
	}), method === 'GET' ? noRead : noAnswer);
}
