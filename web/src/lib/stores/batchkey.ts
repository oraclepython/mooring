import type { BatchOp } from './batch';
import { strip } from './secrets';

/** Each kind of request keeps the Idempotency-Key of its attempt that has had no answer yet, with the queue it was made for. */
export type Kind = 'batch' | 'change-set';
const ITEMS: Record<Kind, string> = { batch: 'mooring-batch-attempt', 'change-set': 'mooring-change-set-attempt' };
type Attempt = { key: string; queue: string };

/** unstored holds an attempt only while storage cannot, so a retry in this tab still works. */
const unstored: Partial<Record<Kind, Attempt>> = {};

function read(kind: Kind): Attempt | null {
	const held = unstored[kind];
	if (held) return held;
	try {
		return JSON.parse(globalThis.localStorage?.getItem(ITEMS[kind]) ?? 'null') as Attempt | null;
	} catch {
		return null;
	}
}

const queueOf = (ops: BatchOp[]) => JSON.stringify(ops.map(strip));

/** attemptOpen is true when the kind's attempt without an answer was made for exactly these ops; it creates nothing. */
export function attemptOpen(kind: Kind, ops: BatchOp[]): boolean {
	return read(kind)?.queue === queueOf(ops);
}

/**
 * attemptKey is the key for this press of the kind's button: the kept one when it was made for exactly this queue
 * (a retry), else a new one, stored before the request is sent. A secretRef is part of the compared text; a secret never is.
 */
export function attemptKey(kind: Kind, ops: BatchOp[]): string {
	const queue = queueOf(ops);
	const old = read(kind);
	if (old?.queue === queue) return old.key;
	const key = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
	const attempt = { key, queue };
	try {
		globalThis.localStorage?.setItem(ITEMS[kind], JSON.stringify(attempt));
		delete unstored[kind];
	} catch {
		unstored[kind] = attempt;
	}
	return key;
}

/** attemptDone ends the kind's attempt: the API has answered it. */
export function attemptDone(kind: Kind): void {
	delete unstored[kind];
	try {
		globalThis.localStorage?.removeItem(ITEMS[kind]);
	} catch {
		/* storage blocked: nothing was stored */
	}
}
