import { writable } from 'svelte/store';
import { api } from '../api/client';
import type { components } from '../api/schema';
import { onNotification } from './drift';

export type Notification = components['schemas']['Notification'];

export const notifications = writable<Notification[]>([]);
/** The server's count of all unread notifications. */
export const unread = writable(0);

let gen = 0;

export function resetNotifications(): void {
	notifications.set([]);
	unread.set(0);
	gen++;
}

function merge(list: Notification[], incoming: Notification[]): Notification[] {
	const ids = new Set(incoming.map((n) => n.id));
	return [...incoming, ...list.filter((n) => !ids.has(n.id))];
}

/** startNotifications loads the unread ones, then prepends each SSE notification; returns the stop function. */
export function startNotifications(): () => void {
	void (async () => {
		const my = ++gen;
		try {
			const r = await api.GET('/v1/notifications', { params: { query: { unread: '1' } } });
			if (my !== gen || !r.data) return;
			const d = r.data;
			notifications.update((l) => merge(l, d.items));
			unread.set(d.unread);
		} catch {
			// the bell stays as it was; the next event or load corrects it
		}
	})();
	return onNotification((n) => {
		let fresh = true;
		notifications.update((l) => {
			fresh = !l.some((x) => x.id === n.id);
			return merge(l, [n]);
		});
		if (fresh && !n.read_at) unread.update((c) => c + 1);
	});
}

/** loadAllNotifications replaces the list with the newest page of all notifications. */
export async function loadAllNotifications(): Promise<boolean> {
	const my = ++gen;
	try {
		const r = await api.GET('/v1/notifications', {});
		if (my !== gen || !r.data) return !!r.data;
		notifications.set(r.data.items);
		unread.set(r.data.unread);
		return true;
	} catch {
		return false;
	}
}

export async function markRead(id: string): Promise<void> {
	const r = await api.POST('/v1/notifications/{id}/read', { params: { path: { id } } });
	if (!r.response.ok) return;
	const at = new Date().toISOString();
	let was = false;
	notifications.update((l) => l.map((n) => (n.id === id ? ((was = !n.read_at), { ...n, read_at: n.read_at ?? at }) : n)));
	if (was) unread.update((c) => Math.max(0, c - 1));
}

export async function markAllRead(): Promise<void> {
	const r = await api.POST('/v1/notifications/read');
	if (!r.response.ok) return;
	const at = new Date().toISOString();
	notifications.update((l) => l.map((n) => ({ ...n, read_at: n.read_at ?? at })));
	unread.set(0);
}
