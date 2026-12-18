import { writable } from 'svelte/store';
import { api } from '../api/client';
import type { components } from '../api/schema';

export const instance = writable<components['schemas']['Instance'] | null>(null);

/** loadInstance reads GET /v1/instance; a failure leaves the store as it was. */
export async function loadInstance(): Promise<void> {
	try {
		const { data } = await api.GET('/v1/instance');
		if (data) instance.set(data);
	} catch {
		// the header falls back to the host name
	}
}
