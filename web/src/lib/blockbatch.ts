// What queued steps say about a block. A nested create names its branch by position, so the queue
// decides which changes of the block around it are safe. Bodies come from localStorage.
import type { BatchOp } from './stores/batch';

const bodyOf = (op: BatchOp): Record<string, unknown> => (op.body && typeof op.body === 'object' ? (op.body as Record<string, unknown>) : {});

/** the queued creates inside block `id`, with the branch each goes into ('' is the block's own body) */
export const nestedSteps = (ops: BatchOp[], id: string): { n: number; branch: string }[] =>
	ops.flatMap((op, n) => {
		if (op.method !== 'POST' || op.path !== `/v1/blocks/${id}/blocks`) return [];
		const b = bodyOf(op).branch;
		return [{ n, branch: typeof b === 'string' ? b : '' }];
	});

/** the queued change of block `id` that sends its branches, or null */
export function branchPatch(ops: BatchOp[], id: string): number | null {
	const n = ops.findIndex((op) => op.method === 'PATCH' && op.path === `/v1/blocks/${id}` && ['elsifs', 'else', 'cases', 'default'].some((k) => k in bodyOf(op)));
	return n < 0 ? null : n;
}
