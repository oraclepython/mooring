import { writable } from 'svelte/store';
import { api } from '../api/client';

export type DraftSummary = { changes: number; warnings: number };

export const draft = writable<DraftSummary>({ changes: 0, warnings: 0 });

/** refreshDraft reloads the draft bar numbers from GET /v1/draft. */
export async function refreshDraft(): Promise<void> {
	const { data } = await api.GET('/v1/draft');
	if (data) draft.set({ changes: data.changes.length, warnings: data.warnings.length });
}
