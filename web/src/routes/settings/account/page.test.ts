import { cleanup, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import Page from './+page.svelte';

beforeEach(() => {
	vi.stubGlobal('fetch', async (req: Request) => {
		if (new URL(req.url, 'http://x').pathname.endsWith('/v1/tokens'))
			return Response.json({ items: [{ id: 'tok-aaa', scope: '', created_at: '2026-12-01T10:00:00Z', current: false }, { id: 'tok-bbb', scope: 'leases', created_at: '2026-12-02T10:00:00Z', current: true }] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

it('lists the tokens and marks this session', async () => {
	render(Page);
	expect(await screen.findByText('tok-aaa')).toBeTruthy();
	expect(screen.getByText('tok-bbb')).toBeTruthy();
	expect(screen.getAllByText('this session').length).toBe(1);
	expect(screen.getByText(/mooring-api token create/)).toBeTruthy();
});
