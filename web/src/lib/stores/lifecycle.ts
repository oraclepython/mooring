import { writable } from 'svelte/store';
import { api, problemOf, type Problem } from '../api/client';
import type { ListQuery } from '../listquery';
import type { PageAnswer } from '../paged.svelte';
import type { components } from '../api/schema';

export type LifecycleRow = components['schemas']['LifecycleRow'];
export type LifecycleStatus = components['schemas']['LifecycleStatus'];
export type LifecycleState = LifecycleStatus['state'];
export type LifecycleSettings = components['schemas']['LifecycleSettings'];
export type LifecycleEffect = components['schemas']['LifecycleEffect'];
export type Counts = components['schemas']['LifecycleResult']['counts'];

/** Ruling 15e-15: web copy only. */
export const staleHint = 'Apple device? Check that Private Wi-Fi Address is Fixed or Off for this network.';

export const counts = writable<Counts | null>(null);
export const actionError = writable<Problem | null>(null);

let gen = 0;
export function resetLifecycle(): void {
	counts.set(null);
	actionError.set(null);
	gen++;
}

const states: string[] = ['active', 'stale', 'not_tracked', 'never_seen'] satisfies LifecycleState[];
/** stateOf is the state the address names; anything else is All. */
export const stateOf = (v: string | undefined): LifecycleState | '' => (v && states.includes(v) ? (v as LifecycleState) : '');

/** readRows reads one page of the table and sets the counts; counts of an older request are dropped. */
export async function readRows({ filters, offset, limit }: ListQuery): Promise<PageAnswer<LifecycleRow>> {
	const my = ++gen;
	const state = stateOf(filters.state);
	const r = await api.GET('/v1/lifecycle', { params: { query: { ...(state && { state }), ...(filters.q && { q: filters.q }), limit, offset } } });
	if (!r.data) return { rows: [], total: 0, problem: problemOf(r.response, r.error) };
	if (my === gen) counts.set(r.data.counts);
	return { rows: r.data.items, total: r.data.page?.total ?? r.data.items.length, problem: null };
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
