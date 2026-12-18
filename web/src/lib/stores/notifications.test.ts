import { get } from 'svelte/store';
import { render, screen, waitFor, fireEvent } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import Header from '../components/Header.svelte';
import Page from '../../routes/monitoring/notifications/+page.svelte';
import { connectDrift } from './drift';
import { loadAllNotifications, loadMoreNotifications, notifications, notificationsNext, resetNotifications, startNotifications, unread } from './notifications';
import { fmtDays } from './lifecycle';

class FakeES {
	static made: FakeES[] = [];
	onopen: (() => void) | null = null;
	listeners: Record<string, ((e: { data: string }) => void)[]> = {};
	constructor(public url: string) {
		FakeES.made.push(this);
	}
	addEventListener(n: string, f: (e: { data: string }) => void) {
		(this.listeners[n] ??= []).push(f);
	}
	close() {}
	fire(n: string, data: unknown) {
		for (const f of this.listeners[n] ?? []) f({ data: JSON.stringify(data) });
	}
}
const note = (n: number, over: Record<string, unknown> = {}) => ({ id: `n${n}`, type: 'lifecycle-stale-held', severity: 'warn', title: `title ${n}`, entity: '', detail: null, time: '2026-12-10T10:00:00Z', read_at: null, ...over });
let serverUnread = 1;
let failRead = false;
let override: ((u: URL) => Promise<Response> | null) | null = null;
let calls: { method: string; path: string; search: string }[] = [];
beforeEach(() => {
	vi.stubGlobal('matchMedia', () => ({ matches: false }));
	FakeES.made = [];
	calls = [];
	serverUnread = 1;
	failRead = false;
	override = null;
	resetNotifications();
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, search: u.search });
		const o = override?.(u);
		if (o) return o;
		if (failRead && req.method === 'POST') return new Response('x', { status: 500 });
		if (u.pathname === '/v1/notifications' && req.method === 'GET') {
			const items = u.searchParams.get('unread') ? [note(1)] : [note(1), note(2, { read_at: '2026-12-10T11:00:00Z' })];
			return Response.json({ items, next: '', unread: serverUnread });
		}
		if (u.pathname === '/v1/notifications/read') return Response.json({ marked: 1 });
		if (u.pathname.endsWith('/read')) return Response.json(note(1, { read_at: 'x' }));
		return new Response('?', { status: 500 });
	});
});

it('the bell shows the unread count and follows an SSE notification', async () => {
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	render(Header);
	const bell = await screen.findByRole('link', { name: /Notifications/ });
	await waitFor(() => expect(bell).toHaveTextContent('1'));
	expect(calls.find((c) => c.path === '/v1/notifications')?.search).toBe('?unread=1');
	FakeES.made[0].fire('notification', note(3));
	await waitFor(() => expect(bell).toHaveTextContent('2'));
	expect(get(notifications)[0].id).toBe('n3');
	close();
});

it('the bell count is hidden at 0', async () => {
	render(Header);
	const bell = await screen.findByRole('link', { name: /Notifications/ });
	await waitFor(() => expect(get(unread)).toBe(1));
	unread.set(0);
	await waitFor(() => expect(bell).not.toHaveTextContent('1'));
	expect(bell.querySelector('.badge')).toBeNull();
});

it('Mark all read zeroes the count', async () => {
	render(Page);
	expect(await screen.findByText('title 2')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Mark all read' }));
	await waitFor(() => expect(get(unread)).toBe(0));
	expect(calls.some((c) => c.method === 'POST' && c.path === '/v1/notifications/read')).toBe(true);
	expect(get(notifications).every((n) => n.read_at)).toBe(true);
});

it('mark one read', async () => {
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Mark read' }));
	await waitFor(() => expect(get(unread)).toBe(0));
	expect(calls.some((c) => c.method === 'POST' && c.path === '/v1/notifications/n1/read')).toBe(true);
});

it('the bell reloads the count when the SSE stream reopens', async () => {
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	render(Header);
	await waitFor(() => expect(get(unread)).toBe(1));
	serverUnread = 4;
	FakeES.made[0].onopen!();
	await waitFor(() => expect(get(unread)).toBe(4));
	close();
});

it('logout clears the badge', async () => {
	render(Header);
	await waitFor(() => expect(get(unread)).toBe(1));
	await fireEvent.click(screen.getByRole('button', { name: 'Log out' }));
	await waitFor(() => expect(get(unread)).toBe(0));
});

it('the bell label carries the unread count', async () => {
	render(Header);
	expect(await screen.findByRole('link', { name: 'Notifications, 1 unread' })).toBeInTheDocument();
});

it('a failed mark read shows an alert and keeps the count', async () => {
	render(Page);
	await waitFor(() => expect(get(unread)).toBe(1));
	failRead = true;
	await fireEvent.click(await screen.findByRole('button', { name: 'Mark read' }));
	expect(await screen.findByText('The notification could not be marked read')).toBeInTheDocument();
	expect(get(unread)).toBe(1);
});

it('an older load that resolves last does not overwrite a newer one', async () => {
	let release1!: () => void;
	let n = 0;
	override = (u) => {
		if (u.pathname !== '/v1/notifications') return null;
		n++;
		if (n === 1) return new Promise<Response>((res) => (release1 = () => res(Response.json({ items: [note(1)], next: '', unread: 1 }))));
		return Promise.resolve(Response.json({ items: [note(7)], next: '', unread: 1 }));
	};
	const first = loadAllNotifications();
	await waitFor(() => expect(n).toBe(1));
	await loadAllNotifications();
	release1();
	await first;
	expect(get(notifications).map((x) => x.id)).toEqual(['n7']);
});

it('an unread reload during the full load keeps the full list and its cursor', async () => {
	let release!: () => void;
	override = (u) => {
		if (u.pathname !== '/v1/notifications') return null;
		if (u.searchParams.get('unread')) return Promise.resolve(Response.json({ items: [note(1)], next: '', unread: 1 }));
		return new Promise<Response>((res) => (release = () => res(Response.json({ items: [note(1), note(2)], next: 'c9', unread: 1 }))));
	};
	const all = loadAllNotifications();
	await waitFor(() => expect(release).toBeTypeOf('function'));
	const stop = startNotifications();
	await waitFor(() => expect(calls.some((c) => c.search === '?unread=1')).toBe(true));
	await new Promise((r) => setTimeout(r, 10));
	release();
	await all;
	stop();
	expect(get(notifications).map((x) => x.id)).toEqual(['n1', 'n2']);
	expect(get(notificationsNext)).toBe('c9');
});

it('a Load more page in flight during logout appends nothing', async () => {
	notificationsNext.set('c1');
	let release!: () => void;
	override = (u) => {
		if (u.pathname !== '/v1/notifications') return null;
		return new Promise<Response>((res) => (release = () => res(Response.json({ items: [note(5)], next: 'c2', unread: 1 }))));
	};
	const more = loadMoreNotifications();
	await waitFor(() => expect(release).toBeTypeOf('function'));
	resetNotifications();
	release();
	await more;
	expect(get(notifications)).toEqual([]);
	expect(get(notificationsNext)).toBe('');
});

it('Load more appends the next page', async () => {
	override = (u) => {
		if (u.pathname !== '/v1/notifications') return null;
		if (u.searchParams.get('next') === 'c1') return Promise.resolve(Response.json({ items: [note(2), note(3)], next: '', unread: 1 }));
		return Promise.resolve(Response.json({ items: [note(1), note(2)], next: 'c1', unread: 1 }));
	};
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
	await waitFor(() => expect(get(notifications).map((x) => x.id)).toEqual(['n1', 'n2', 'n3']));
	await waitFor(() => expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull());
	expect(loadMoreNotifications).toBeTypeOf('function');
});

it('fmtDays pluralises', () => {
	expect([0, 1, 2].map(fmtDays)).toEqual(['0 days', '1 day', '2 days']);
});
