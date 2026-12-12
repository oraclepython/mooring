import { writable } from 'svelte/store';
import { api } from '../api/client';
import { refreshDraft } from './draft';

/** sessionExpired is true while the login overlay must cover the page. */
export const sessionExpired = writable(false);

let installed = false;

/** installAuthGuard: any 401 after login shows the overlay; any successful write refreshes the draft bar. */
export function installAuthGuard(): void {
	if (installed) return;
	installed = true;
	api.use({
		onResponse({ request, response }) {
			const path = new URL(request.url, 'http://x').pathname;
			if (path === '/api/v1/session') return undefined;
			if (response.status === 401) sessionExpired.set(true);
			else if (request.method !== 'GET' && response.ok) void refreshDraft();
			return undefined;
		}
	});
}

/** safeNext accepts only a target that resolves to this origin (the URL parser drops tabs and newlines, so no pattern matching). */
export function safeNext(next: string | null | undefined): string {
	if (!next) return '/';
	try {
		const u = new URL(next, location.origin);
		if (u.origin === location.origin) return u.pathname + u.search + u.hash;
	} catch {
		// unparsable: fall through
	}
	return '/';
}

/** checkSession: true when logged in. */
export async function checkSession(): Promise<boolean> {
	const { response } = await api.GET('/v1/session');
	return response.status === 200;
}

export async function logout(): Promise<void> {
	await api.DELETE('/v1/session');
}
