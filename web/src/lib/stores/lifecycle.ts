import { writable } from 'svelte/store';
import { api, problemOf, type Problem } from '../api/client';
import type { components } from '../api/schema';

export type LifecycleRow = components['schemas']['LifecycleRow'];
export type LifecycleStatus = components['schemas']['LifecycleStatus'];
export type LifecycleState = LifecycleStatus['state'];
export type LifecycleSettings = components['schemas']['LifecycleSettings'];
export type LifecycleEffect = components['schemas']['LifecycleEffect'];
export type Counts = components['schemas']['LifecycleResult']['counts'];

/** Ruling 15e-15: web copy only. */
export const staleHint = 'Apple device? Check that Private Wi-Fi Address is Fixed or Off for this network.';

export const rows = writable<LifecycleRow[]>([]);
export const counts = writable<Counts | null>(null);
export const rowsError = writable<Problem | null>(null);
export const actionError = writable<Problem | null>(null);

let gen = 0;
export function resetLifecycle(): void {
	rows.set([]);
	counts.set(null);
	rowsError.set(null);
	actionError.set(null);
	gen++;
}

/** loadRows reads the table; an answer to an older request is dropped. */
export async function loadRows(state: LifecycleState | '', q: string): Promise<void> {
	const my = ++gen;
	const query: { state?: LifecycleState; q?: string } = {};
	if (state) query.state = state;
	if (q) query.q = q;
	try {
		const r = await api.GET('/v1/lifecycle', { params: { query } });
		if (my !== gen) return;
		if (r.data) {
			rows.set(r.data.items);
			counts.set(r.data.counts);
			rowsError.set(null);
		} else rowsError.set(problemOf(r.response, r.error));
	} catch {
		if (my === gen) rowsError.set({ status: 0, title: 'The lifecycle list could not be read' });
	}
}

/** daysUntil is the whole days from now to t; null for no date. */
export function daysUntil(t: string | null | undefined): number | null {
	if (!t) return null;
	return Math.max(0, Math.floor((new Date(t).getTime() - Date.now()) / 86400000));
}

/** fmtDays writes a day count with its unit. */
export function fmtDays(n: number): string {
	return n === 1 ? '1 day' : `${n} days`;
}

/** trackHost starts a dhcpack watch on a host; true on success. */
export async function trackHost(hostId: string): Promise<boolean> {
	try {
		const r = await api.POST('/v1/watches', { body: { type: 'dhcpack', target_kind: 'host', target: hostId, notify: false } });
		actionError.set(problemOf(r.response, r.error));
		return r.response.ok;
	} catch {
		actionError.set({ status: 0, title: 'The request failed; check the connection' });
		return false;
	}
}

/** untrackWatch deletes the tracking watch; true on success. */
export async function untrackWatch(watchId: string): Promise<boolean> {
	try {
		const r = await api.DELETE('/v1/watches/{id}', { params: { path: { id: watchId } } });
		actionError.set(problemOf(r.response, r.error));
		return r.response.ok;
	} catch {
		actionError.set({ status: 0, title: 'The request failed; check the connection' });
		return false;
	}
}
