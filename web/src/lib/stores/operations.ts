import { writable, get } from 'svelte/store';
import { api } from '../api/client';

export type Step = { step: string; state: string; at: string };
export type Operation = { id: string; kind: string; steps: Step[]; result?: { http_status: number; body: unknown } } | null;
export type StepEvent = { id: string; kind: string; step: string; state: string; at: string };
export type ResultEvent = { id: string; kind: string; status: string; http_status: number; body: unknown };

/** The operation (deployment, restore or restart) whose console is open. */
export const operation = writable<Operation>(null);

export function startOperation(id: string, kind: string) {
	operation.set({ id, kind, steps: [] });
}

/** onDeployStep records the latest state of a step, one row per step name in order of arrival. */
export function onDeployStep(ev: StepEvent) {
	operation.update((o) => {
		if (!o || o.id !== ev.id) return o;
		const row = { step: ev.step, state: ev.state, at: ev.at };
		const i = o.steps.findIndex((s) => s.step === ev.step);
		const steps = i < 0 ? [...o.steps, row] : o.steps.map((s, j) => (j === i ? row : s));
		return { ...o, steps };
	});
}

export function onDeployResult(ev: ResultEvent) {
	operation.update((o) => (o && o.id === ev.id ? { ...o, result: { http_status: ev.http_status, body: ev.body } } : o));
}

/** loadOperation reads the operation's steps and result from the API (after a reload or a missed event). */
export async function loadOperation(id: string, kind: 'deployment' | 'restart'): Promise<void> {
	try {
		const r =
			kind === 'deployment'
				? await api.GET('/v1/deployments/{id}', { params: { path: { id } } })
				: await api.GET('/v1/dhcpd/restarts/{id}', { params: { path: { id } } });
		if (!r.data) return;
		const d = r.data as { steps?: Step[]; result?: { http_status: number; body: unknown } };
		const cur = get(operation);
		operation.set({
			id,
			kind,
			steps: d.steps ?? (cur?.id === id ? cur.steps : []),
			result: d.result ?? (cur?.id === id ? cur.result : undefined)
		});
	} catch {
		// the console keeps what it has; the next event or reconnect tries again
	}
}
