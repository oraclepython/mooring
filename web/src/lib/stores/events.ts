import { get, writable } from 'svelte/store';
import { api, problemOf, type Problem } from '../api/client';
import type { components } from '../api/schema';

export type DhcpEvent = components['schemas']['DhcpEvent'];
export type EventFilter = { types: string[]; ip: string; mac: string };

export const eventTypes = ['dhcpack', 'dhcprelease', 'decline', 'abandoned', 'no-free-leases', 'ddns-update', 'ddns-failure', 'dhcpd-started', 'dhcpd-config-error', 'dhcpd-died', 'gap', 'stream-hung'] as const;

const LIMIT = 100;
const noFilter: EventFilter = { types: [], ip: '', mac: '' };

/** The loaded rows, newest first, unique by id. */
export const events = writable<DhcpEvent[]>([]);
export const nextCursor = writable('');
export const eventsError = writable<Problem | null>(null);
/** Set when a reconnect read suggests events were missed; cleared by the next loadEvents. */
export const gapNotice = writable(false);
/** Live events that could not be read (malformed payload or a handler error) since the page was reset. */
export const eventsDropped = writable(0);
/** ddns-failure events since the last dismiss: live ones, and those missed while the stream was down. */
export const ddns = writable<{ count: number; latest: DhcpEvent } | null>(null);

let filter: EventFilter = noFilter;
let loaded = false;
/** Bumped by every loadEvents; an answer to an older request is dropped. */
let gen = 0;
/** a loadEvents is waiting for its answer */
let loading = false;
/** ids of the live rows added while refetchEvents reads; null when it does not */
let arrived: Set<string> | null = null;
let counted = new Set<string>();
/** the known failures were read once; until then a read only fills counted */
let primed = false;

export function resetEvents(): void {
	events.set([]);
	nextCursor.set('');
	eventsError.set(null);
	ddns.set(null);
	filter = noFilter;
	loaded = false;
	loading = false;
	gen++;
	gapNotice.set(false);
	eventsDropped.set(0);
	counted = new Set();
	primed = false;
}

function query(f: EventFilter, cursor?: string) {
	const q: { type?: components['schemas']['DhcpEventType'][]; ip?: string; mac?: string; limit: number; before?: string } = { limit: LIMIT };
	if (f.types.length) q.type = f.types as components['schemas']['DhcpEventType'][];
	if (f.ip) q.ip = f.ip;
	if (f.mac) q.mac = f.mac.trim().toLowerCase();
	if (cursor) q.before = cursor;
	return { params: { query: q } };
}

const readFailure: Problem = { status: 0, title: 'The events could not be read', detail: 'The request failed; check the connection and reload.' };

/** getPage reads one page; a thrown fetch error becomes a failed answer instead of a rejection. */
async function getPage(f: EventFilter, cursor?: string) {
	try {
		return await api.GET('/v1/dhcp-events', query(f, cursor));
	} catch {
		return null;
	}
}

const newest = (a: DhcpEvent, b: DhcpEvent) => Date.parse(b.time) - Date.parse(a.time) || b.seq - a.seq;

function merge(have: DhcpEvent[], add: DhcpEvent[]): DhcpEvent[] {
	const ids = new Set(have.map((e) => e.id));
	const fresh = add.filter((e) => !ids.has(e.id));
	return fresh.length ? [...have, ...fresh].sort(newest) : have;
}

/** leaveEvents: the Events page is gone; stop collecting rows until it loads again. */
export function leaveEvents(): void {
	loaded = false;
	loading = false;
	gen++;
	events.set([]);
	nextCursor.set('');
	eventsError.set(null);
	gapNotice.set(false);
}

export const appliedFilter = () => filter;

/** loadEvents reads the first page for a filter and replaces the rows. */
export async function loadEvents(f: EventFilter): Promise<void> {
	filter = f;
	loaded = true;
	loading = true;
	arrived = null;
	const my = ++gen;
	const r = await getPage(f);
	if (my !== gen) return;
	loading = false;
	gapNotice.set(false);
	if (!r?.data) {
		eventsError.set(r ? problemOf(r.response, r.error) : readFailure);
		return;
	}
	const data = r.data;
	eventsError.set(null);
	events.set([...data.items].sort(newest));
	nextCursor.set(data.next);
}

/** loadMore appends the page after the cursor. */
export async function loadMore(): Promise<void> {
	const cursor = get(nextCursor);
	if (!cursor) return;
	const my = gen;
	const r = await getPage(filter, cursor);
	if (my !== gen || get(nextCursor) !== cursor) return; // the list was rebuilt meanwhile: this page would leave a hole
	if (!r?.data) {
		eventsError.set(r ? problemOf(r.response, r.error) : readFailure);
		return;
	}
	const data = r.data;
	eventsError.set(null);
	events.update((l) => merge(l, data.items));
	nextCursor.set(data.next);
}

/** reloadEvents re-reads the first page and merges by id (on SSE reconnect); a no-op until a page was loaded. */
export async function reloadEvents(): Promise<void> {
	if (!loaded) return;
	const my = gen;
	const heldIds = new Set(get(events).map((e) => e.id));
	const r = await getPage(filter);
	if (my !== gen) return;
	if (!r?.data) {
		eventsError.set(r ? problemOf(r.response, r.error) : readFailure);
		return;
	}
	const data = r.data;
	eventsError.set(null);
	// a full page sharing no row with what we held: some in between may be missing (no next: the page is everything there is)
	if (heldIds.size && data.next && !data.items.some((e) => heldIds.has(e.id))) gapNotice.set(true);
	events.update((l) => merge(l, data.items));
}

/** refetchEvents rebuilds the list from its first page after the server skipped events: rows older than the page go
 * ("load more" reads them again), so no hole is left; live rows newer than the page stay. A no-op until a page was loaded. */
export async function refetchEvents(): Promise<void> {
	if (!loaded) return;
	if (loading) return loadEvents(filter); // the rows shown may still be another filter's: replace them all
	const my = ++gen; // an older load-more answer must not be added after this page
	const live = (arrived ??= new Set<string>());
	const r = await getPage(filter);
	if (my !== gen) return;
	arrived = null;
	if (!r?.data) {
		gapNotice.set(true); // some rows are known to be missing
		eventsError.set(r ? problemOf(r.response, r.error) : readFailure);
		return;
	}
	const data = r.data;
	eventsError.set(null);
	gapNotice.set(false);
	const page = [...data.items].sort(newest);
	events.update((l) => merge(page, page.length ? l.filter((e) => newest(e, page[0]) < 0 || live.has(e.id)) : l));
	nextCursor.set(data.next);
}

/** syncDdns runs at every (re)open of the stream: the first read notes the failures already there, later ones count those missed while the stream was down. */
export async function syncDdns(): Promise<void> {
	const r = await getPage({ types: ['ddns-failure'], ip: '', mac: '' });
	if (!r?.data?.items) return; // the next reopen tries again (test stubs answer without items)
	const fresh = r.data.items.filter((e) => !counted.has(e.id));
	for (const e of fresh) counted.add(e.id);
	const first = !primed;
	primed = true;
	if (first || !fresh.length) return;
	const latest = [...fresh].sort(newest)[0];
	ddns.update((d) => ({ count: (d?.count ?? 0) + fresh.length, latest: d && newest(d.latest, latest) < 0 ? d.latest : latest }));
}

function matches(f: EventFilter, e: DhcpEvent): boolean {
	if (f.types.length && !f.types.includes(e.type)) return false;
	if (f.ip && e.ip !== f.ip) return false;
	if (f.mac && e.mac.toLowerCase() !== f.mac.trim().toLowerCase()) return false;
	return true;
}

/** onDhcpEvent takes one live SSE event: the DDNS counter, and the rows when it matches the filter. */
export function onDhcpEvent(e: DhcpEvent): void {
	if (e.type === 'ddns-failure' && !counted.has(e.id)) {
		counted.add(e.id);
		ddns.update((d) => ({ count: (d?.count ?? 0) + 1, latest: e }));
	}
	if (loaded && matches(filter, e)) {
		arrived?.add(e.id);
		events.update((l) => merge(l, [e]));
	}
}

/** dismissDdns clears the band until the next new failure. */
export function dismissDdns(): void {
	ddns.set(null);
}
