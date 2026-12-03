import { writable } from 'svelte/store';
import { api } from '../api/client';

export type DraftSummary = { changes: number; warnings: number };

export const draft = writable<DraftSummary>({ changes: 0, warnings: 0 });

/** refreshDraft reloads the draft bar numbers from GET /v1/draft. */
export async function refreshDraft(): Promise<void> {
	const { data } = await api.GET('/v1/draft');
	// The OpenAPI Draft schema has no `warnings` yet; read it when the API sends it.
	const warnings = (data as { warnings?: unknown[] } | undefined)?.warnings;
	if (data) draft.set({ changes: data.changes?.length ?? 0, warnings: warnings?.length ?? 0 });
}
