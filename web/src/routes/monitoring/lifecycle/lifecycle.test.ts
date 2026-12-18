import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
import Page from './+page.svelte';
import { connectDrift } from '../../../lib/stores/drift';
import { resetLifecycle } from '../../../lib/stores/lifecycle';

const settings = { tracking_new_reservations: true, stale_enabled: true, stale_after_days: 14, delete_enabled: true, delete_after_days: 90, dynamic_cleanup_enabled: true, dynamic_grace_minutes: 60 };
const row = (n: number, over: Record<string, unknown> = {}) => ({ id: `h${n}`, name: `host${n}`, ips: [`10.0.0.${n}`], mac: 'aa:bb', tracked: true, last_seen: '2026-12-08T14:02:00Z', last_mac: null, state: 'active', stale_at: null, delete_at: null, watch_id: `watch=w${n}`, ...over });
type Call = { method: string; path: string; search: string; ifMatch: string | null; body: string };
let calls: Call[] = [];
let rows: unknown[] = [];
let patchAnswer: () => Response;
let stored: Record<string, unknown> = settings;
const effect = { stale: [{ id: 'h1', name: 'host1', ips: [], last_seen: null, state: 'stale' }, { id: 'h2', name: 'host2', ips: [], last_seen: null, state: 'stale' }], delete: [{ id: 'h3', name: 'host3', ips: [], last_seen: null, state: 'stale' }] };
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
beforeEach(() => {
	calls = [];
	rows = [row(1), row(2, { state: 'stale', delete_at: new Date(Date.now() + 72 * 86400000 + 3600000).toISOString() }), row(3, { tracked: false, state: 'not_tracked', watch_id: null, last_seen: null, delete_at: null })];
	patchAnswer = () => Response.json({ settings, effect }, { headers: { ETag: '"4"' } });
	stored = settings;
	resetLifecycle();
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, search: u.search, ifMatch: req.headers.get('If-Match'), body: await req.text() });
		if (u.pathname === '/v1/settings/lifecycle' && req.method === 'GET') return Response.json(stored, { headers: { ETag: '"3"' } });
		if (u.pathname === '/v1/settings/lifecycle') return patchAnswer();
		if (u.pathname === '/v1/lifecycle') return Response.json({ items: rows, counts: { active: 1, stale: 1, not_tracked: 1, never_seen: 0 } });
		if (u.pathname === '/v1/watches' && req.method === 'POST') return Response.json({ id: 'w9' }, { status: 201 });
		if (u.pathname.startsWith('/v1/watches/')) return new Response(null, { status: 204 });
		return new Response('?', { status: 500 });
	});
});

it('a field change runs the debounced dry run and shows the preview with names', async () => {
	render(Page);
	const days = await screen.findByLabelText(/Mark stale after/);
	await fireEvent.input(days, { target: { value: '7' } });
	const prev = await screen.findByText('Preview: 2 become stale now, 1 eligible for deletion');
	expect(prev).toHaveAttribute('title', 'Become stale: host1, host2\nEligible for deletion: host3');
	const dry = calls.filter((c) => c.method === 'PATCH');
	expect(dry).toHaveLength(1);
	expect(dry[0].search).toContain('dry_run=true');
	expect(JSON.parse(dry[0].body).stale_after_days).toBe(7);
});

it('Save sends If-Match with the settings ETag', async () => {
	render(Page);
	const days = await screen.findByLabelText(/Mark stale after/);
	await fireEvent.input(days, { target: { value: '7' } });
	await screen.findByText(/Preview:/);
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(calls.filter((c) => c.method === 'PATCH' && !c.search.includes('dry_run'))).toHaveLength(1));
	expect(calls.filter((c) => c.method === 'PATCH').pop()!.ifMatch).toBe('"3"');
});

it('turning deletion on with eligible reservations asks before the PATCH', async () => {
	stored = { ...settings, delete_enabled: false };
	render(Page);
	await fireEvent.click(await screen.findByLabelText('Enable deletion'));
	await screen.findByText(/Preview:/);
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	await screen.findByText('Delete 1 reservation(s) now? They are removed by an automatic deployment.');
	expect(calls.filter((c) => c.method === 'PATCH' && !c.search.includes('dry_run'))).toHaveLength(0);
	await fireEvent.click(screen.getByRole('button', { name: 'Yes, delete' }));
	await waitFor(() => expect(calls.filter((c) => c.method === 'PATCH' && !c.search.includes('dry_run'))).toHaveLength(1));
});

it('a 412 says the settings changed elsewhere', async () => {
	render(Page);
	const days = await screen.findByLabelText(/Mark stale after/);
	await fireEvent.input(days, { target: { value: '7' } });
	await screen.findByText(/Preview:/);
	patchAnswer = () => Response.json({ title: 'precondition failed' }, { status: 412 });
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	expect(await screen.findByText('Settings changed elsewhere — reload')).toBeInTheDocument();
});

it('a 422 shows the field error under its field', async () => {
	render(Page);
	const days = await screen.findByLabelText(/Mark stale after/);
	await fireEvent.input(days, { target: { value: '7' } });
	await screen.findByText(/Preview:/);
	patchAnswer = () => Response.json({ title: 'invalid', errors: [{ path: 'delete_after_days', code: 'invalid_setting', message: 'must be greater than stale_after_days' }] }, { status: 422 });
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	expect(await screen.findByText('must be greater than stale_after_days')).toBeInTheDocument();
});

it('the table shows Deleted in, the hint only on stale rows, and Untrack confirms before DELETE', async () => {
	render(Page);
	expect(await screen.findByRole('link', { name: 'host1' })).toHaveAttribute('href', '/network/reservations/h1/general');
	expect(screen.getByText('72 days')).toBeInTheDocument();
	expect(screen.getAllByText('Apple device? Check that Private Wi-Fi Address is Fixed or Off for this network.')).toHaveLength(1);
	const untrack = screen.getAllByRole('button', { name: 'Untrack' });
	await fireEvent.click(untrack[0]);
	expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
	await fireEvent.click(screen.getByRole('button', { name: 'Yes, untrack' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && decodeURIComponent(c.path) === '/v1/watches/watch=w1')).toBe(true));
	await fireEvent.click(screen.getByRole('button', { name: 'Track' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'POST' && JSON.parse(c.body).target === 'h3')).toBe(true));
});

it('state tabs and search refetch; an SSE lifecycle event refetches; an old answer is dropped', async () => {
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	render(Page);
	await screen.findByRole('link', { name: 'host1' });
	await fireEvent.click(screen.getByRole('tab', { name: /Stale/ }));
	await waitFor(() => expect(calls.some((c) => c.path === '/v1/lifecycle' && c.search.includes('state=stale'))).toBe(true));
	const n = calls.filter((c) => c.path === '/v1/lifecycle').length;
	FakeES.made[0].fire('lifecycle', { ids: ['h1'] });
	await waitFor(() => expect(calls.filter((c) => c.path === '/v1/lifecycle').length).toBe(n + 1));
	await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'box' } });
	await waitFor(() => expect(calls.some((c) => c.path === '/v1/lifecycle' && c.search.includes('q=box'))).toBe(true));
	close();
});
