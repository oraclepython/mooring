import { writable } from 'svelte/store';
import type { BatchOp } from './batch';

// Key secrets of queued steps, by secretRef. Never persisted, never logged; gone on reload.
const held = new Map<string, string>();
/** heldRefs changes when a secret is held or forgotten, so the page can mark steps; it holds references, never secrets. */
export const heldRefs = writable<ReadonlySet<string>>(new Set());
const publish = () => heldRefs.set(new Set(held.keys()));

const KEY_PATH = /^\/v1\/keys(\/[^/]+)?$/;
const bodyOf = (o: BatchOp) => (o.body && typeof o.body === 'object' && !Array.isArray(o.body) ? (o.body as Record<string, unknown>) : null);
const newRef = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');

/** strip removes a key step's secret from the op without keeping it (the last guard before storage). */
export function strip(o: BatchOp): BatchOp {
	const b = bodyOf(o);
	if (!KEY_PATH.test(o.path) || !b || !('secret' in b)) return o;
	const { secret: _secret, ...rest } = b;
	return { ...o, body: rest };
}
/** hold keeps a key step's secret in memory and returns the op without it, with its reference. */
export function hold(o: BatchOp): BatchOp {
	const s = bodyOf(o)?.secret;
	if (!KEY_PATH.test(o.path) || typeof s !== 'string' || s === '') return strip(o);
	const secretRef = newRef();
	held.set(secretRef, s);
	publish();
	return { ...strip(o), secretRef };
}
/** forSending is the op as the API takes it: method, path and body, with the held secret. */
export function forSending(o: BatchOp): { method: BatchOp['method']; path: string; body?: unknown } {
	const s = o.secretRef === undefined ? undefined : held.get(o.secretRef);
	return { method: o.method, path: o.path, body: s === undefined ? o.body : { ...bodyOf(o), secret: s } };
}
/** secretLost: the step had a secret that this tab no longer holds. */
export const secretLost = (o: BatchOp): boolean => o.secretRef !== undefined && !held.has(o.secretRef);
/** keepOnly forgets the secrets no queued step refers to. */
export function keepOnly(ops: BatchOp[]): void {
	const used = new Set(ops.map((o) => o.secretRef));
	let gone = false;
	for (const r of held.keys()) if (!used.has(r)) gone = held.delete(r) || gone;
	if (gone) publish();
}
let epoch = 0;
/** secretEpoch grows with every forgetSecrets: whoever waited across one must not hold a secret again. */
export const secretEpoch = (): number => epoch;
export function forgetSecrets(): void {
	epoch++;
	if (!held.size) return;
	held.clear();
	publish();
}
