import { get } from 'svelte/store';
import { answered, api, problemOf, type Problem } from './api/client';
import { draftEtag } from './api/etag';
import type { components } from './api/schema';
import { batch, queue, replace, type BatchOp } from './stores/batch';
import { forgetSecrets, forSending, secretEpoch, secretLost, strip } from './stores/secrets';

type Finding = components['schemas']['Finding'];
export type StageAnswer = { ok: true; warnings: Finding[] } | { ok: false; problem: Problem };

const isObj = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);

/** candidate is the batch as it would be after staging op: appended, or replacing a step. */
export function candidate(ops: BatchOp[], op: BatchOp, at?: number): { operations: BatchOp[]; step: number; replaces: number } {
	let j = -1;
	let next = op;
	if (at !== undefined && at >= 0 && at < ops.length) {
		j = at;
	} else if ((op.method === 'PUT' && /^\/v1\/profile\/subnets\/[^/]+$/.test(op.path)) || (op.method === 'PATCH' && /^\/v1\/pools\/[^/]+$/.test(op.path))) {
		j = ops.findIndex((o) => o.method === op.method && o.path === op.path);
		if (j >= 0 && op.method === 'PATCH') {
			const q = ops[j].body;
			next = { ...op, body: { ...(isObj(q) ? q : {}), ...(isObj(op.body) ? op.body : {}) } };
		}
	}
	if (j < 0) return { operations: [...ops, op], step: ops.length, replaces: -1 };
	return { operations: ops.map((o, k) => (k === j ? next : o)), step: j, replaces: j };
}

let chain: Promise<unknown> = Promise.resolve();

/**
 * stage asks the backend to check op as a batch step; only an accepted op is queued.
 * Calls run one after the other, so each builds its candidate from the batch the previous one left.
 * ifMatch, when given, is the draft ETag the caller read its data at; else the current one is read.
 */
export function stage(op: BatchOp, at?: number, ifMatch?: string): Promise<StageAnswer> {
	const run = chain.then(() => stageNow(op, at, ifMatch));
	chain = run.catch(() => undefined);
	return run;
}

async function stageNow(op: BatchOp, at?: number, ifMatch?: string): Promise<StageAnswer> {
	const at0 = secretEpoch();
	const etag = ifMatch ?? (await draftEtag());
	if (etag === null) return { ok: false, problem: { status: 0, title: 'The draft ETag could not be read; reload the page' } };
	const c = candidate(get(batch), op, at);
	const lost = c.operations.findIndex(secretLost);
	// Typing a lost secret again while another step's is lost too: the API would refuse the batch for that other step, so no
	// step could ever be repaired. The step is otherwise the one accepted before; Test checks the whole batch later.
	const old = at === undefined ? undefined : get(batch)[at];
	const plain = (o: BatchOp) => JSON.stringify([o.method, o.path, strip(o).body]);
	if (lost >= 0 && old && secretLost(old) && !op.secretRef && plain(op) === plain(old)) {
		replace(at!, op);
		return { ok: true, warnings: [] };
	}
	if (lost >= 0) return { ok: false, problem: { status: 0, title: `Step ${lost + 1} of the batch holds a key secret that was not kept; edit that step and type it again, or remove it` } };
	const { data, response, error } = await answered(api.POST('/v1/draft/batch/check', {
		params: { header: { 'If-Match': etag } },
		body: { operations: c.operations.map(forSending), step: c.step }
	}), { status: 0, title: 'No answer from the API; nothing was queued. Try again.' });
	if (response.ok && data) {
		const staged = c.operations[c.step];
		if (c.replaces >= 0) replace(c.replaces, staged);
		else queue(staged);
		if (secretEpoch() !== at0) forgetSecrets();
		return { ok: true, warnings: data.warnings ?? [] };
	}
	return { ok: false, problem: problemOf(response, error) ?? { status: response.status } };
}

/** stepErrors splits a refusal into errors of step and errors of other steps ("step n: message"). */
export function stepErrors(p: Problem, step: number): { own: { path: string; message: string }[]; other: { n: number; message: string }[] } {
	const own: { path: string; message: string }[] = [];
	const other: { n: number; message: string }[] = [];
	for (const e of p.errors ?? []) {
		const m = /^operations\[(\d+)\](?:\.(.*))?$/.exec(e.path ?? '');
		if (!m) own.push({ path: e.path ?? '', message: e.message });
		else if (Number(m[1]) === step) own.push({ path: m[2] ?? '', message: e.message });
		else other.push({ n: Number(m[1]) + 1, message: e.message });
	}
	return { own, other };
}
