import { writable } from 'svelte/store';
import { api } from '../api/client';
import type { components } from '../api/schema';
import { onOpen, onOperationEvent } from './drift';

type Kind = components['schemas']['OperationItem']['kind'];

/** The operations that wait for an answer: how many, and the id and kind of the one to name: a deployment first, else the newest ('' when none). */
export const waiting = writable<{ total: number; id: string; kind: Kind | '' }>({ total: 0, id: '', kind: '' });

/** Numbers the reads; an answer older than the latest is dropped. */
let seq = 0;

async function refresh(): Promise<void> {
	const mine = ++seq;
	try {
		const { data } = await api.GET('/v1/operations', { params: { query: { status: 'needs_attention' } } });
		if (mine !== seq || !data) return;
		const first = data.operations.find((o) => o.kind === 'deployment') ?? data.operations[0];
		waiting.set({ total: data.page.total ?? 0, id: first?.id ?? '', kind: first?.kind ?? '' });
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
		waiting.set({ total: 0, id: '', kind: '' });
	};
}
