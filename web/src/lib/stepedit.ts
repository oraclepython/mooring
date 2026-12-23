import { goto } from '$app/navigation';
import { page } from '$app/state';
import { get } from 'svelte/store';
import type { Problem } from './api/client';
import { stage } from './stage';
import { globalHref } from './globaltabs';
import { batch, type BatchOp } from './stores/batch';

/** Step is a queued step that this page queued and is now being edited (?step=N). */
export type Step = { n: number; op: BatchOp; form: string };
export type StepState = { kind: 'none' } | { kind: 'edit'; step: Step } | { kind: 'stale' };

const pathOf = (form: string): string => {
	const p = new URL(form, 'http://x').pathname;
	try {
		return decodeURIComponent(p);
	} catch {
		return p;
	}
};

/** canonicalForm maps a form path queued before the tabbed entity pages (`/reservations/<id>`, `/subnets/<id>`, `/pools/<id>` with an optional `?edit=…`, their `/new` pages, `/global`, `/settings/dhcp/<section>`, the options and statements tabs of `/config/global`, `/keys`, `/zones`, `/option-defs` and `/option-defs/spaces`) to its page today; other forms are returned unchanged. */
export function canonicalForm(form: string): string {
	const u = new URL(form, 'http://x');
	const m = /^\/(reservations|subnets|pools)\/([^/]+)$/.exec(u.pathname);
	if (m) {
		const root = m[1] === 'reservations' ? '/network/reservations' : m[1] === 'subnets' ? '/network/subnets' : '/network/pools';
		if (m[2] === 'new') return `${root}/new` + u.search;
		const e = u.searchParams.get('edit');
		const tab = e === 'statement' ? 'statements' : e?.startsWith('option:') ? 'options' : 'general';
		return `${root}/${m[2]}/${tab}` + u.search;
	}
	const c = /^\/(keys|zones|option-defs|option-defs\/spaces)\/([^/]+)$/.exec(u.pathname);
	if (c) {
		const root = c[1] === 'option-defs/spaces' ? '/config/option-spaces' : `/config/${c[1]}`;
		return (c[2] === 'new' ? `${root}/new` : `${root}/${c[2]}/general`) + u.search;
	}
	const g = /^\/(?:global|config\/global|settings\/dhcp)(?:\/([^/]+))?$/.exec(u.pathname);
	if (g) return globalHref(g[1], u.search);
	return form;
}

/** stepState reads ?step=N once: a valid index whose op's form path is this page is step-edit mode; any other step is stale. */
export function stepState(): StepState {
	const raw = page.url.searchParams.get('step');
	if (raw === null) return { kind: 'none' };
	const n = /^\d+$/.test(raw) ? Number(raw) : -1;
	const op = get(batch)[n];
	if (op?.form && pathOf(canonicalForm(op.form)) === pathOf(page.url.pathname)) return { kind: 'edit', step: { n, op, form: op.form } };
	return { kind: 'stale' };
}

/** The queued body, as a plain object (empty when there is none). */
export const bodyOf = (s: Step): Record<string, unknown> => (s.op.body && typeof s.op.body === 'object' ? (s.op.body as Record<string, unknown>) : {});

export type Row = { kind: 'option'; name: string } | { kind: 'statement' } | { kind: 'block'; id?: string };
/** rowOf reads the ?edit= marker of the form: which option, statement or block of the entity page the step is. */
export function rowOf(s: Step): Row | null {
	const e = new URL(s.form, 'http://x').searchParams.get('edit');
	if (e === 'statement') return { kind: 'statement' };
	if (e?.startsWith('option:')) return { kind: 'option', name: e.slice('option:'.length) };
	if (e === 'block') return { kind: 'block' };
	if (e?.startsWith('block:')) return { kind: 'block', id: e.slice('block:'.length) };
	return null;
}
/** entityStep is the step when it is the entity's own form (not an option, statement or block). */
export const entityStep = (st: StepState): Step | null => (st.kind === 'edit' && !rowOf(st.step) ? st.step : null);
/** rowStep is the step when it is an option, statement or block of this page. */
export const rowStep = (st: StepState): Step | null => (st.kind === 'edit' && rowOf(st.step) ? st.step : null);

/** finishStep asks the backend to check the step; accepted: it replaces the step in place and returns to the Batch page. Refused: the problem, nothing changed. */
export async function finishStep(step: Step, op: BatchOp, ifMatch?: string): Promise<Problem | null> {
	const typed = (op.body as { secret?: unknown } | undefined)?.secret;
	const ref = !typed && step.op.secretRef ? { secretRef: step.op.secretRef } : {};
	const ans = await stage({ ...op, form: op.form ?? step.form, ...ref }, step.n, ifMatch);
	if (!ans.ok) return ans.problem;
	await goto('/operations/batch');
	return null;
}
export const cancelStep = (): Promise<void> => goto('/operations/batch');
