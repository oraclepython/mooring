import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
import LifecycleBlock from './LifecycleBlock.svelte';

import type { LifecycleStatus } from '../stores/lifecycle';
const st = (over: Partial<LifecycleStatus> = {}): LifecycleStatus => ({ tracked: true, last_seen: '2026-12-08T14:02:00Z', last_mac: 'aa:bb', state: 'stale' as const, stale_at: '2026-12-09T00:00:00Z', delete_at: null, watch_id: 'watch=w1', ...over });
let calls: { method: string; path: string; body: string }[] = [];
beforeEach(() => {
	calls = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, body: await req.text() });
		return req.method === 'DELETE' ? new Response(null, { status: 204 }) : Response.json({ id: 'w2' }, { status: 201 });
	});
});

it('shows the fields and the stale hint; Untrack asks first, then DELETEs', async () => {
	const changed = vi.fn();
	render(LifecycleBlock, { hostId: 'h1', name: 'xboxs', status: st(), onchange: changed });
	expect(screen.getByText('stale')).toBeInTheDocument();
	expect(screen.getByText('Apple device? Check that Private Wi-Fi Address is Fixed or Off for this network.')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Untrack' }));
	expect(calls).toHaveLength(0);
	await fireEvent.click(screen.getByRole('button', { name: 'Yes, untrack' }));
	await waitFor(() => expect(calls[0]?.method).toBe('DELETE'));
	expect(decodeURIComponent(calls[0].path)).toBe('/v1/watches/watch=w1');
	await waitFor(() => expect(changed).toHaveBeenCalled());
});

it('Track posts the host watch; no hint when active', async () => {
	render(LifecycleBlock, { hostId: 'h1', name: 'x', status: st({ tracked: false, state: 'not_tracked', watch_id: null }), onchange: () => {} });
	expect(screen.queryByText(/Apple device/)).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: 'Track' }));
	await waitFor(() => expect(calls[0]?.method).toBe('POST'));
	expect(JSON.parse(calls[0].body)).toEqual({ type: 'dhcpack', target_kind: 'host', target: 'h1', notify: false });
});
