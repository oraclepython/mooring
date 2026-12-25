import type { BatchOp } from './batch';
import { strip } from './secrets';

/** The Idempotency-Key of the Stage that has had no answer yet, with the queue it was made for. */
const ITEM = 'mooring-batch-attempt';
type Attempt = { key: string; queue: string };

/** unstored holds the attempt only while storage cannot, so a retry in this tab still works. */
let unstored: Attempt | null = null;

function read(): Attempt | null {
	if (unstored) return unstored;
	try {
		return JSON.parse(globalThis.localStorage?.getItem(ITEM) ?? 'null') as Attempt | null;
	} catch {
		return null;
	}
}

/**
 * attemptKey is the key for this press of Stage: the kept one when it was made for exactly this queue (a retry),
 * else a new one, stored before the request is sent. A secretRef is part of the compared text; a secret never is.
 */
export function attemptKey(ops: BatchOp[]): string {
	const queue = JSON.stringify(ops.map(strip));
	const old = read();
	if (old?.queue === queue) return old.key;
	const key = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
	const attempt = { key, queue };
	try {
		globalThis.localStorage?.setItem(ITEM, JSON.stringify(attempt));
		unstored = null;
	} catch {
		unstored = attempt;
	}
	return key;
}

/** attemptDone ends the attempt: the API has answered it. */
export function attemptDone(): void {
	unstored = null;
	try {
		globalThis.localStorage?.removeItem(ITEM);
	} catch {
		/* storage blocked: nothing was stored */
	}
}
