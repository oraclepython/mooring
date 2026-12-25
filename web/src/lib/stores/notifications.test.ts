import { get } from 'svelte/store';
import { render, screen, waitFor, fireEvent } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../testing-page.svelte';
import Header from '../components/Header.svelte';
import Page from '../../routes/monitoring/notifications/+page.svelte';
import { connectDrift } from './drift';
import { markRead, notifications, pageUnread, resetNotifications, unread } from './notifications';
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
	pg.url = new URL('http://x/monitoring/notifications');
	vi.mocked(goto).mockReset();
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(String(to), pg.url);
	});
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
			return Response.json({ items, next: '', unread: serverUnread, page: { total: items.length } });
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

it('Mark all read zeroes the count and marks the rows shown', async () => {
	render(Page);
	expect(await screen.findByText('title 2')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Mark all read' }));
	await waitFor(() => expect(get(unread)).toBe(0));
	expect(calls.some((c) => c.method === 'POST' && c.path === '/v1/notifications/read')).toBe(true);
	await waitFor(() => expect(screen.queryByRole('button', { name: 'Mark read' })).toBeNull());
});

it('mark one read', async () => {
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Mark read' }));
	await waitFor(() => expect(get(unread)).toBe(0));
	expect(calls.some((c) => c.method === 'POST' && c.path === '/v1/notifications/n1/read')).toBe(true);
	await waitFor(() => expect(screen.queryByRole('button', { name: 'Mark read' })).toBeNull());
});

it('mark read lowers the count by one for a notification the store does not hold, once', async () => {
	unread.set(5);
	await Promise.all([markRead(note(1)), markRead(note(1))]);
	expect(get(unread)).toBe(4);
	await markRead(note(2, { read_at: 'x' }));
	expect(get(unread)).toBe(4);
	expect(get(notifications)).toEqual([]);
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

/** paged answers GET /v1/notifications from a list the test can grow. */
function paged(all: ReturnType<typeof note>[]) {
	override = (u) => {
		if (u.pathname !== '/v1/notifications') return null;
		const offset = Number(u.searchParams.get('offset') ?? 0);
		const limit = Number(u.searchParams.get('limit'));
		return Promise.resolve(Response.json({ items: all.slice(offset, offset + limit), unread: all.length, page: { total: all.length } }));
	};
}
const titles = () => [...document.querySelectorAll('.notes strong')].map((e) => e.textContent);
const later = (n: number) => note(n, { time: `2026-12-11T10:00:0${n}Z` });

it('page 1 takes a live notification at the top and keeps the page size', async () => {
	pg.url = new URL('http://x/monitoring/notifications?limit=2');
	paged([note(2), note(1)]);
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	render(Page);
	await waitFor(() => expect(titles()).toEqual(['title 2', 'title 1']));
	FakeES.made[0].fire('notification', later(3));
	await waitFor(() => expect(titles()).toEqual(['title 3', 'title 2']));
	expect(screen.getByText('1–2 of 3')).toBeInTheDocument();
	close();
});

it('a later page stands still, says "1 new" and goes to page 1', async () => {
	pg.url = new URL('http://x/monitoring/notifications?offset=2&limit=2');
	paged([note(3), note(2), note(1)]);
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	render(Page);
	await waitFor(() => expect(titles()).toEqual(['title 1']));
	FakeES.made[0].fire('notification', later(4));
	expect(await screen.findByText('1 new')).toBeInTheDocument();
	expect(titles()).toEqual(['title 1']);
	await fireEvent.click(screen.getByRole('button', { name: 'Go to the newest' }));
	expect(pg.url.search).toBe('?limit=2');
	close();
});

it('a reopened stream reads page 1 again', async () => {
	const all = [note(1)];
	paged(all);
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	render(Page);
	await waitFor(() => expect(titles()).toEqual(['title 1']));
	all.unshift(later(2));
	FakeES.made[0].onopen!();
	await waitFor(() => expect(titles()).toEqual(['title 2', 'title 1']));
	close();
});

it('a failed read shows the problem', async () => {
	override = (u) => (u.pathname === '/v1/notifications' ? Promise.resolve(Response.json({ title: 'Bad things', status: 500 }, { status: 500 })) : null);
	render(Page);
	expect(await screen.findByText(/Bad things/)).toBeInTheDocument();
});

it('fmtDays pluralises', () => {
	expect([0, 1, 2].map(fmtDays)).toEqual(['0 days', '1 day', '2 days']);
});

it('the unread count of an older page read, or of one before a logout, is dropped', () => {
	const older = pageUnread();
	const newer = pageUnread();
	newer(3);
	older(9);
	expect(get(unread)).toBe(3);
	const late = pageUnread();
	resetNotifications();
	late(7);
	expect(get(unread)).toBe(0);
});
