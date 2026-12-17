import { writable } from 'svelte/store';
import { api, problemOf, type Problem } from '../api/client';
import type { components } from '../api/schema';

export type MooringSettings = components['schemas']['MooringSettings'];
export type MooringOrigin = components['schemas']['MooringSettingsOrigin'];
export type MooringPatch = components['schemas']['MooringSettingsPatch'];
export type MooringResponse = components['schemas']['MooringSettingsResponse'];
export type MooringState = { settings: MooringSettings; origin: MooringOrigin; version: number; etag: string };

export const mooring = writable<MooringState | null>(null);

/** loadMooring reads the settings and keeps the ETag; false when it failed. */
export async function loadMooring(): Promise<boolean> {
	try {
		const r = await api.GET('/v1/settings/mooring');
		if (!r.data) return false;
		mooring.set({ settings: r.data.settings, origin: r.data.origin, version: r.data.version, etag: r.response.headers.get('ETag') ?? '' });
		return true;
	} catch {
		return false;
	}
}

export type SaveResult = { ok: true; data: MooringResponse } | { ok: false; problem: Problem };

/** saveMooring sends the patch with If-Match; dry stores nothing. A stored change updates the store. */
export async function saveMooring(patch: MooringPatch, dry: boolean, etag: string): Promise<SaveResult> {
	try {
		const r = await api.PATCH('/v1/settings/mooring', { params: { query: dry ? { dry_run: 'true' } : {}, header: { 'If-Match': etag } }, body: patch });
		if (!r.data) return { ok: false, problem: problemOf(r.response, r.error) ?? { status: r.response.status, title: 'The save failed' } };
		if (!dry) mooring.set({ settings: r.data.settings, origin: r.data.origin, version: r.data.version, etag: r.response.headers.get('ETag') ?? etag });
		return { ok: true, data: r.data };
	} catch {
		return { ok: false, problem: { status: 0, title: 'The save failed; check the connection' } };
	}
}
