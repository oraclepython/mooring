import { writable } from 'svelte/store';
import { hold, keepOnly, strip } from './secrets';

/** form is the app route (path + query) of the page that queued the step; it is never sent to the API. */
export type BatchOp = { method: 'POST' | 'PUT' | 'PATCH' | 'DELETE'; path: string; body?: unknown; form?: string;
	/** a key step whose secret is held in memory only (stores/secrets.ts); never sent */
	secretRef?: string;
};

const KEY = 'mooring-batch-v2';
const OLD_KEY = 'mooring-batch';

const METHODS = ['POST', 'PUT', 'PATCH', 'DELETE'];

/** wellShaped is a shape check only: a method, a /v1/ path, an optional body. */
function wellShaped(o: unknown): o is BatchOp {
	if (typeof o !== 'object' || o === null) return false;
	const { method, path } = o as { method?: unknown; path?: unknown };
	return typeof method === 'string' && METHODS.includes(method) && typeof path === 'string' && path.startsWith('/v1/');
}

/** A link to it stays on this site: the URL parser reads `\` as `/` and drops tabs. */
const local = (f: string): boolean => {
	try {
		return new URL(f, 'http://x').origin === 'http://x';
	} catch {
		return false;
	}
};

/** validForm: an app route, starting with / and never the API's /v1/. */
const validForm = (f: unknown): f is string => typeof f === 'string' && f.startsWith('/') && !f.startsWith('//') && local(f) && !/^\/v1(\/|\?|$)/.test(f);

/** clean drops a form that is not an app route, keeping the op. */
function clean(o: BatchOp): BatchOp {
	let r = o;
	if ('form' in r && !validForm(r.form)) {
		const { form: _form, ...rest } = r;
		r = rest;
	}
	if ('secretRef' in r && !(typeof r.secretRef === 'string' && /^[0-9a-f]{32}$/.test(r.secretRef))) {
		const { secretRef: _ref, ...rest } = r;
		r = rest;
	}
	return r;
}

function parse(raw: string | null | undefined): BatchOp[] {
	try {
		const v = JSON.parse(raw ?? '[]');
		return Array.isArray(v) ? v.filter(wellShaped).map(clean).map(strip) : [];
	} catch {
		return [];
	}
}
const load = (): BatchOp[] => parse(globalThis.localStorage?.getItem(KEY));

/** legacy holds the steps an earlier version queued under the old key: they name entities by name, cannot be used, and are shown once for re-entry. */
export const legacy = writable<BatchOp[]>([]);
try {
	const old = globalThis.localStorage?.getItem(OLD_KEY);
	if (old != null) {
		legacy.set(parse(old));
		globalThis.localStorage?.removeItem(OLD_KEY);
	}
} catch {
	/* storage blocked: nothing to migrate */
}

/** batch is the queue of operations, kept in this browser (ruling 10c-2). */
export const batch = writable<BatchOp[]>(load());

batch.subscribe((ops) => {
	const safe = ops.map(strip);
	try {
		globalThis.localStorage?.setItem(KEY, JSON.stringify(safe));
	} catch {
		/* storage full or blocked: the queue still works for this session */
	}
	keepOnly(ops);
});

// Another tab wrote the queue: follow it, so no tab resurrects a staged batch.
if (typeof window !== 'undefined') {
	window.addEventListener('storage', (e) => {
		if (e.key === KEY) batch.set(parse(e.newValue));
	});
}

export function queue(op: BatchOp): void {
	const kept = hold(op);
	batch.update((ops) => [...ops, kept]);
}
/** replace puts op at index i, keeping the step's position. */
export function replace(i: number, op: BatchOp): void {
	const kept = hold(op);
	batch.update((ops) => (i < 0 || i >= ops.length ? ops : ops.map((o, k) => (k === i ? kept : o))));
}
export function remove(i: number): void {
	batch.update((ops) => ops.filter((_, k) => k !== i));
}
export function move(i: number, j: number): void {
	batch.update((ops) => {
		if (i < 0 || j < 0 || i >= ops.length || j >= ops.length || i === j) return ops;
		const next = [...ops];
		const [o] = next.splice(i, 1);
		next.splice(j, 0, o);
		return next;
	});
}
export function clear(): void {
	batch.set([]);
}
