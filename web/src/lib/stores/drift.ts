import { writable } from 'svelte/store';
import { api } from '../api/client';

export type DriftState = {
	id: string;
	kind: 'clear' | 'reformatted' | 'unparseable' | 'drift';
	detected_at: string;
	summary?: string;
	parse_error?: string;
	draft_overlap?: { index: number; reason: string }[];
} | null;

export const drift = writable<DriftState>(null);

export type DhcpdLoad = { state: string; started_at: string; file_changed_at: string } | null;
export const dhcpdLoad = writable<DhcpdLoad>(null);

let es: EventSource | null = null;
const listeners = new Set<(s: DriftState) => void>();

/** refreshDrift reads GET /v1/drift once and sets the store. */
export async function refreshDrift(): Promise<void> {
	const { data } = await api.GET('/v1/drift');
	if (data) {
		drift.set((data.current as DriftState) ?? null);
		dhcpdLoad.set((data.dhcpd as DhcpdLoad) ?? null);
	}
}

/** connect opens the one EventSource (idempotent); returns the close function. */
export function connectDrift(open: (url: string) => EventSource = (u) => new EventSource(u)): () => void {
	if (!es) {
		const src = open('/v1/events');
		es = src;
		src.onopen = () => void refreshDrift();
		src.addEventListener('drift', (e) => {
			let s: DriftState;
			try {
				s = JSON.parse((e as MessageEvent).data) as DriftState;
			} catch {
				return;
			}
			drift.set(s);
			for (const f of listeners) f(s);
			void refreshDrift();
		});
		src.addEventListener('dhcpd', () => void refreshDrift());
	}
	return () => {
		es?.close();
		es = null;
	};
}

/** onDrift registers a listener for every drift event; returns an unsubscribe. */
export function onDrift(f: (s: DriftState) => void): () => void {
	listeners.add(f);
	return () => listeners.delete(f);
}
