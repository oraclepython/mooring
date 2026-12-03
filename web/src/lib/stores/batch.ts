import { writable } from 'svelte/store';

export type BatchOp = { method: 'POST' | 'PUT' | 'PATCH' | 'DELETE'; path: string; body?: unknown };

const KEY = 'mooring-batch';

function load(): BatchOp[] {
	try {
		const v = JSON.parse(globalThis.localStorage?.getItem(KEY) ?? '[]');
		return Array.isArray(v) ? v : [];
	} catch {
		return [];
	}
}

/** batch is the queue of operations, kept in this browser (ruling 10c-2). */
export const batch = writable<BatchOp[]>(load());

batch.subscribe((ops) => {
	try {
		globalThis.localStorage?.setItem(KEY, JSON.stringify(ops));
	} catch {
		/* storage full or blocked: the queue still works for this session */
	}
});

export function queue(op: BatchOp): void {
	batch.update((ops) => [...ops, op]);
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
