import { writable } from 'svelte/store';
import { api } from '../api/client';
import type { components } from '../api/schema';

export type DhcpEvent = components['schemas']['DhcpEvent'];
export type EventFilter = { types: string[]; ip: string; mac: string };

export const eventTypes = ['dhcpack', 'dhcprelease', 'decline', 'abandoned', 'no-free-leases', 'ddns-update', 'ddns-failure', 'dhcpd-started', 'dhcpd-config-error', 'dhcpd-died', 'gap', 'stream-hung'] as const;

/** Live events that could not be read (malformed payload or a handler error) since the Events page was opened. */
export const eventsDropped = writable(0);
/** ddns-failure events since the last dismiss: live ones, and those missed while the stream was down. */
export const ddns = writable<{ count: number; latest: DhcpEvent } | null>(null);

const eventListeners = new Set<(e: DhcpEvent) => void>();
const resyncListeners = new Set<() => void>();
let counted = new Set<string>();
/** the known failures were read once; until then a read only fills counted */
let primed = false;

export function resetEvents(): void {
	ddns.set(null);
	eventsDropped.set(0);
	counted = new Set();
	primed = false;
}

/** onEvent registers a listener for every live event; returns the function that stops it. */
export function onEvent(f: (e: DhcpEvent) => void): () => void {
	eventListeners.add(f);
	return () => eventListeners.delete(f);
}

/** onEventsResync registers a listener for when events may have been missed; returns the function that stops it. */
export function onEventsResync(f: () => void): () => void {
	resyncListeners.add(f);
	return () => resyncListeners.delete(f);
}

/** resyncEvents: the stream was (re)opened, or the server skipped events. */
export function resyncEvents(): void {
	for (const f of resyncListeners) f();
}

/** newest sorts by time, then seq, newest first. */
export const newest = (a: DhcpEvent, b: DhcpEvent) => Date.parse(b.time) - Date.parse(a.time) || b.seq - a.seq;

/** syncDdns runs at every (re)open of the stream: the first read notes the failures already there, later ones count those missed while the stream was down. */
export async function syncDdns(): Promise<void> {
	// a failed or thrown read: the next reopen tries again (test stubs answer without items)
	const r = await api.GET('/v1/dhcp-events', { params: { query: { type: ['ddns-failure'], limit: 100 } } }).catch(() => null);
	if (!r?.data?.items) return;
	const fresh = r.data.items.filter((e) => !counted.has(e.id));
	for (const e of fresh) counted.add(e.id);
	const first = !primed;
	primed = true;
	if (first || !fresh.length) return;
	const latest = [...fresh].sort(newest)[0];
	ddns.update((d) => ({ count: (d?.count ?? 0) + fresh.length, latest: d && newest(d.latest, latest) < 0 ? d.latest : latest }));
}

/** matches: whether the server's filter would take this event (exact ip and mac, mac whatever its case). */
export function matches(f: EventFilter, e: DhcpEvent): boolean {
	if (f.types.length && !f.types.includes(e.type)) return false;
	if (f.ip && e.ip !== f.ip) return false;
	if (f.mac && e.mac.toLowerCase() !== f.mac.trim().toLowerCase()) return false;
	return true;
}

/** onDhcpEvent takes one live SSE event: the DDNS counter, and the listeners. */
export function onDhcpEvent(e: DhcpEvent): void {
	if (e.type === 'ddns-failure' && !counted.has(e.id)) {
		counted.add(e.id);
		ddns.update((d) => ({ count: (d?.count ?? 0) + 1, latest: e }));
	}
	for (const f of eventListeners) f(e);
}

/** dismissDdns clears the band until the next new failure. */
export function dismissDdns(): void {
	ddns.set(null);
}
