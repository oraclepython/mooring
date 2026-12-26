import { writable } from 'svelte/store';
import { api } from '../api/client';
import type { components } from '../api/schema';
import { onNotification, onOpen } from './drift';

export type Notification = components['schemas']['Notification'];

export const notifications = writable<Notification[]>([]);
/** The server's count of all unread notifications. */
export const unread = writable(0);

let pageGen = 0; // the unread counts read with the Notifications page
let unreadGen = 0; // the unread reload on SSE open
const marked = new Set<string>(); // marked read here: counted once

export function resetNotifications(): void {
	notifications.set([]);
	unread.set(0);
	marked.clear();
	pageGen++;
	unreadGen++;
}

function merge(list: Notification[], incoming: Notification[]): Notification[] {
	const ids = new Set(incoming.map((n) => n.id));
	return [...incoming, ...list.filter((n) => !ids.has(n.id))];
}

/** startNotifications loads the unread ones, then prepends each SSE notification; returns the stop function. */
async function loadUnread(): Promise<void> {
	const my = ++unreadGen;
	try {
		const r = await api.GET('/v1/notifications', { params: { query: { unread: '1' } } });
		if (my !== unreadGen || !r.data) return;
		const d = r.data;
		notifications.update((l) => merge(l, d.items));
		unread.set(d.unread);
	} catch {
		// the bell stays as it was; the next event or load corrects it
	}
}

export function startNotifications(): () => void {
	void loadUnread();
	const offOpen = onOpen(() => void loadUnread());
	const offNote = onNotification((n) => {
		let fresh = true;
		notifications.update((l) => {
			fresh = !l.some((x) => x.id === n.id);
			return merge(l, [n]);
		});
		if (fresh && !n.read_at) unread.update((c) => c + 1);
	});
	return () => {
		offNote();
		offOpen();
	};
}

/** pageUnread is taken before a page read; the returned function sets the count unless a newer read or a logout came after. */
export function pageUnread(): (count: number) => void {
	const my = ++pageGen;
	return (count) => {
		if (my === pageGen) unread.set(count);
	};
}

/** markRead marks one notification read, whether the store holds it or not; false on failure. */
export async function markRead(note: Notification): Promise<boolean> {
	try {
		const r = await api.POST('/v1/notifications/{id}/read', { params: { path: { id: note.id } } });
		if (!r.response.ok) return false;
		const at = new Date().toISOString();
		notifications.update((l) => l.map((n) => (n.id === note.id ? { ...n, read_at: n.read_at ?? at } : n)));
		if (!note.read_at && !marked.has(note.id)) unread.update((c) => Math.max(0, c - 1));
		marked.add(note.id);
		return true;
	} catch {
		return false;
	}
}

/** markAllRead marks every notification read; false on failure. */
export async function markAllRead(): Promise<boolean> {
	try {
		const r = await api.POST('/v1/notifications/read');
		if (!r.response.ok) return false;
		const at = new Date().toISOString();
		notifications.update((l) => l.map((n) => ({ ...n, read_at: n.read_at ?? at })));
		unread.set(0);
		return true;
	} catch {
		return false;
	}
}
