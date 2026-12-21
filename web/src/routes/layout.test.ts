import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

const nav = vi.hoisted(() => ({ cb: undefined as undefined | (() => unknown), goto: vi.fn() }));
vi.mock('$app/navigation', () => ({
	goto: nav.goto,
	afterNavigate: (cb: () => unknown) => {
		nav.cb = cb;
	}
}));
vi.mock('$app/state', () => ({ page: { url: new URL('http://localhost/global'), params: {} } }));

import Layout from './+layout.svelte';

class FakeES {
	onerror: unknown;
	onmessage: unknown;
	addEventListener() {}
	close() {}
}
beforeEach(() => {
	nav.goto.mockReset();
	vi.stubGlobal('EventSource', FakeES);
	vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
});
afterEach(() => vi.unstubAllGlobals());

it('no answer at the first load says so and Try again recovers', async () => {
	let up = false;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (!up) throw new TypeError('offline');
		const p = new URL(req.url).pathname;
		return p.endsWith('/session') ? new Response('{}', { status: 200 }) : Response.json({ changes: [], warnings: [], effects: [], pre_existing: [] });
	});
	render(Layout, { children: (() => {}) as never });
	await nav.cb?.();
	expect(await screen.findByRole('alert')).toHaveTextContent(/does not answer/);
	up = true;
	await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
	await vi.waitFor(() => expect(screen.queryByText(/does not answer/)).toBeNull());
	expect(nav.goto).not.toHaveBeenCalled();
});

it('a 401 goes to the login page', async () => {
	vi.stubGlobal('fetch', async () => new Response(null, { status: 401 }));
	render(Layout, { children: (() => {}) as never });
	await nav.cb?.();
	await vi.waitFor(() => expect(nav.goto).toHaveBeenCalledWith(expect.stringContaining('/login?next=')));
});
