import { writable } from 'svelte/store';
import { api } from '../api/client';

/** key names the draft's state (base and head revision); '' until it was read once. Pages that show the draft reload when it changes. */
export type DraftSummary = { changes: number; warnings: number; key?: string };

export const draft = writable<DraftSummary>({ changes: 0, warnings: 0, key: '' });

export const draftKey = (d: { base?: string; head?: string }): string => `${d.base ?? ''}/${d.head ?? ''}`;

/** Numbers the reads; an answer older than one already shown is dropped. */
let asked = 0;
let shown = 0;

/** refreshDraft reads GET /v1/draft into the store and returns the answer. The server's `draft` event, every
 * (re)open of the event stream, every write and every navigation call it, so the store follows the draft. */
export async function refreshDraft() {
	const mine = ++asked;
	const r = await api.GET('/v1/draft');
	if (r.data?.changes && mine > shown) {
		shown = mine;
		draft.set({ changes: r.data.changes.length, warnings: r.data.warnings?.length ?? 0, key: draftKey(r.data) });
	}
	return r;
}
