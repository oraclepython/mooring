import { get, writable } from 'svelte/store';
import { api } from '../api/client';
import type { components } from '../api/schema';
import { onNotification, onOpen } from './drift';

export type Notification = components['schemas']['Notification'];

export const notifications = writable<Notification[]>([]);
/** The server's count of all unread notifications. */
export const unread = writable(0);
/** The cursor of the next page of all notifications; empty at the end. */
export const notificationsNext = writable('');

let gen = 0; // full-list loads and Load more
let unreadGen = 0; // the unread reload on SSE open

export function resetNotifications(): void {
	notifications.set([]);
	unread.set(0);
	notificationsNext.set('');
	gen++;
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

/** loadAllNotifications replaces the list with the newest page of all notifications. */
export async function loadAllNotifications(): Promise<boolean> {
	const my = ++gen;
	try {
		const r = await api.GET('/v1/notifications', {});
		if (my !== gen || !r.data) return !!r.data;
		notifications.set(r.data.items);
		notificationsNext.set(r.data.next ?? '');
		unread.set(r.data.unread);
		return true;
	} catch {
		return false;
	}
}

/** loadMoreNotifications appends the next page; false on error. */
export async function loadMoreNotifications(): Promise<boolean> {
	const my = gen;
	try {
		const r = await api.GET('/v1/notifications', { params: { query: { next: get(notificationsNext) } } });
		if (!r.data) return false;
		if (my !== gen) return true;
		const have = new Set(get(notifications).map((n) => n.id));
		const add = r.data.items.filter((n) => !have.has(n.id));
		notifications.update((l) => [...l, ...add]);
		notificationsNext.set(r.data.next ?? '');
		return true;
	} catch {
		return false;
	}
}

/** markRead marks one notification read; false on failure. */
export async function markRead(id: string): Promise<boolean> {
	try {
		const r = await api.POST('/v1/notifications/{id}/read', { params: { path: { id } } });
		if (!r.response.ok) return false;
		const at = new Date().toISOString();
		let was = false;
		notifications.update((l) => l.map((n) => (n.id === id ? ((was = !n.read_at), { ...n, read_at: n.read_at ?? at }) : n)));
		if (was) unread.update((c) => Math.max(0, c - 1));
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
