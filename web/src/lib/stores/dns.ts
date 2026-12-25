import { writable } from 'svelte/store';
import { api, problemOf, type Problem } from '../api/client';
import type { ListQuery } from '../listquery';
import type { PageAnswer } from '../paged.svelte';
import type { components } from '../api/schema';

export type DnsStatus = components['schemas']['DnsStatus'];
export type DnsFinding = components['schemas']['DnsFinding'];
export type DnsKind = DnsFinding['kind'];

export const dnsKinds: DnsKind[] = ['missing_written', 'wrong_overwritten', 'leftover_removed', 'would_write', 'would_remove', 'dynamic_mismatch', 'dynamic_leftover_removed', 'reserved_name_conflict', 'unattributed', 'untracked', 'changed_meanwhile', 'zone_unreachable', 'transfer_refused', 'update_refused'];

export const dnsStatus = writable<DnsStatus | null>(null);
/** Each error is cleared only by the next success of its own request. */
export const statusError = writable<Problem | null>(null);
export const actionError = writable<Problem | null>(null);
export const dnsNotice = writable('');

let statusGen = 0;

export function resetDns(): void {
	dnsStatus.set(null);
	statusError.set(null);
	actionError.set(null);
	dnsNotice.set('');
	statusGen++;
}

const readFailure: Problem = { status: 0, title: 'The DNS data could not be read', detail: 'The request failed; check the connection and reload.' };

/** readFindings reads one page of the findings; only those still open unless open is "false". */
export async function readFindings({ filters, offset, limit }: ListQuery): Promise<PageAnswer<DnsFinding>> {
	const r = await api.GET('/v1/dns/findings', {
		params: {
			query: {
				...(filters.kind && { kind: filters.kind as DnsKind }),
				...(filters.zone && { zone: filters.zone }),
				open: filters.open === 'false' ? 'false' : 'true',
				limit,
				offset
			}
		}
	});
	if (!r.data) return { rows: [], total: 0, problem: problemOf(r.response, r.error) };
	return { rows: r.data.items, total: r.data.page?.total ?? r.data.items.length, problem: null };
}

/** loadStatus reads GET /v1/dns. */
export async function loadStatus(): Promise<void> {
	const my = ++statusGen;
	try {
		const r = await api.GET('/v1/dns');
		if (my !== statusGen) return;
		if (r.data) {
			dnsStatus.set(r.data);
			statusError.set(null);
		} else statusError.set(problemOf(r.response, r.error));
	} catch {
		if (my === statusGen) statusError.set(readFailure);
	}
}

/** checkNow queues a sweep. */
export async function checkNow(): Promise<void> {
	dnsNotice.set('');
	try {
		const r = await api.POST('/v1/dns/sweep');
		if (r.response.status === 202) {
			actionError.set(null);
			dnsNotice.set('Check queued.');
		} else actionError.set(problemOf(r.response, r.error));
	} catch {
		actionError.set(readFailure);
	}
}

/** removeFinding queues the removal of one finding's record; true when it was queued. */
export async function removeFinding(id: string): Promise<boolean> {
	dnsNotice.set('');
	try {
		const r = await api.POST('/v1/dns/findings/{id}/remove', { params: { path: { id } } });
		if (r.response.status === 202) {
			actionError.set(null);
			dnsNotice.set('Removal queued.');
			return true;
		}
		actionError.set(problemOf(r.response, r.error));
	} catch {
		actionError.set(readFailure);
	}
	return false;
}
