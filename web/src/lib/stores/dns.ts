import { get, writable } from 'svelte/store';
import { api, problemOf, type Problem } from '../api/client';
import type { components } from '../api/schema';

export type DnsStatus = components['schemas']['DnsStatus'];
export type DnsFinding = components['schemas']['DnsFinding'];
export type DnsKind = DnsFinding['kind'];
export type DnsFilter = { kind: DnsKind | ''; zone: string; open: boolean };

export const dnsKinds: DnsKind[] = ['missing_written', 'wrong_overwritten', 'leftover_removed', 'would_write', 'would_remove', 'dynamic_mismatch', 'dynamic_leftover_removed', 'reserved_name_conflict', 'unattributed', 'untracked', 'changed_meanwhile', 'zone_unreachable', 'transfer_refused', 'update_refused'];

const LIMIT = 100;
const defaultFilter: DnsFilter = { kind: '', zone: '', open: true };

export const dnsStatus = writable<DnsStatus | null>(null);
export const findings = writable<DnsFinding[]>([]);
export const nextCursor = writable('');
export const dnsError = writable<Problem | null>(null);
export const dnsNotice = writable('');

let filter: DnsFilter = defaultFilter;
let loaded = false;
/** Bumped by every loadFindings; an answer to an older request is dropped. */
let gen = 0;

export function resetDns(): void {
	dnsStatus.set(null);
	findings.set([]);
	nextCursor.set('');
	dnsError.set(null);
	dnsNotice.set('');
	filter = defaultFilter;
	loaded = false;
	gen++;
}

const readFailure: Problem = { status: 0, title: 'The DNS data could not be read', detail: 'The request failed; check the connection and reload.' };

function query(f: DnsFilter, cursor?: string) {
	const q: { kind?: DnsKind; zone?: string; open: 'true' | 'false'; limit: number; before?: string } = { open: f.open ? 'true' : 'false', limit: LIMIT };
	if (f.kind) q.kind = f.kind;
	if (f.zone) q.zone = f.zone;
	if (cursor) q.before = cursor;
	return { params: { query: q } };
}

async function getPage(f: DnsFilter, cursor?: string) {
	try {
		return await api.GET('/v1/dns/findings', query(f, cursor));
	} catch {
		return null;
	}
}

/** loadStatus reads GET /v1/dns. */
export async function loadStatus(): Promise<void> {
	try {
		const r = await api.GET('/v1/dns');
		if (r.data) dnsStatus.set(r.data);
		else dnsError.set(problemOf(r.response, r.error));
	} catch {
		dnsError.set(readFailure);
	}
}

/** loadFindings reads the first page for a filter and replaces the rows. */
export async function loadFindings(f: DnsFilter): Promise<void> {
	filter = f;
	loaded = true;
	const my = ++gen;
	const r = await getPage(f);
	if (my !== gen) return;
	if (!r?.data) {
		dnsError.set(r ? problemOf(r.response, r.error) : readFailure);
		return;
	}
	dnsError.set(null);
	findings.set(r.data.items);
	nextCursor.set(r.data.next);
}

/** loadMore appends the page after the cursor. */
export async function loadMore(): Promise<void> {
	const cursor = get(nextCursor);
	if (!cursor) return;
	const my = gen;
	const r = await getPage(filter, cursor);
	if (my !== gen) return;
	if (!r?.data) {
		dnsError.set(r ? problemOf(r.response, r.error) : readFailure);
		return;
	}
	const data = r.data;
	dnsError.set(null);
	findings.update((l) => {
		const ids = new Set(l.map((x) => x.id));
		return [...l, ...data.items.filter((x) => !ids.has(x.id))];
	});
	nextCursor.set(data.next);
}

/** refreshDns re-reads status and the first page with the current filter (mount and SSE dns). */
export async function refreshDns(): Promise<void> {
	await Promise.all([loadStatus(), loadFindings(loaded ? filter : defaultFilter)]);
}

/** checkNow queues a sweep. */
export async function checkNow(): Promise<void> {
	dnsNotice.set('');
	try {
		const r = await api.POST('/v1/dns/sweep');
		if (r.response.status === 202) {
			dnsError.set(null);
			dnsNotice.set('Check queued.');
		} else dnsError.set(problemOf(r.response, r.error));
	} catch {
		dnsError.set(readFailure);
	}
}

/** removeFinding queues the removal of one finding's record, then reloads. */
export async function removeFinding(id: string): Promise<void> {
	dnsNotice.set('');
	try {
		const r = await api.POST('/v1/dns/findings/{id}/remove', { params: { path: { id } } });
		if (r.response.status === 202) {
			dnsError.set(null);
			dnsNotice.set('Removal queued.');
			await refreshDns();
		} else dnsError.set(problemOf(r.response, r.error));
	} catch {
		dnsError.set(readFailure);
	}
}
