import { get } from 'svelte/store';
import { render, screen, waitFor, fireEvent } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import Header from '../components/Header.svelte';
import Page from '../../routes/monitoring/notifications/+page.svelte';
import { connectDrift } from './drift';
import { notifications, resetNotifications, unread } from './notifications';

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
let calls: { method: string; path: string; search: string }[] = [];
beforeEach(() => {
	vi.stubGlobal('matchMedia', () => ({ matches: false }));
	FakeES.made = [];
	calls = [];
	resetNotifications();
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, search: u.search });
		if (u.pathname === '/v1/notifications' && req.method === 'GET') {
			const items = u.searchParams.get('unread') ? [note(1)] : [note(1), note(2, { read_at: '2026-12-10T11:00:00Z' })];
			return Response.json({ items, next: '', unread: 1 });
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
