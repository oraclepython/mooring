import { writable } from 'svelte/store';
import { api } from '../api/client';
import { onOpen, onOperationEvent } from './drift';

/** The change sets that wait for an answer: how many, and the newest one's id ('' when none). */
export const waiting = writable({ total: 0, id: '' });

/** Numbers the reads; an answer older than the latest is dropped. */
let seq = 0;

async function refresh(): Promise<void> {
	const mine = ++seq;
	try {
		const { data } = await api.GET('/v1/operations', { params: { query: { kind: 'change-set', status: 'needs_attention' } } });
		if (mine !== seq || !data) return;
		waiting.set({ total: data.page.total ?? 0, id: data.operations[0]?.id ?? '' });
	} catch {
		// the band stays as it was; the next event or reconnect reads again
	}
}

/** startChangeSets reads them now, on every operation event and after a reconnect; returns the stop function, which forgets them. */
export function startChangeSets(): () => void {
	void refresh();
	const offOpen = onOpen(() => void refresh());
	const offEvent = onOperationEvent(() => void refresh());
	return () => {
		offOpen();
		offEvent();
		seq++;
		waiting.set({ total: 0, id: '' });
	};
}
