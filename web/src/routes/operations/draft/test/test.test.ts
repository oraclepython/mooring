import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import Page from './+page.svelte';

it('shows the passed line', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ ok: true, problems: [] }));
	render(Page);
	expect(await screen.findByText('dhcpd -t passed')).toBeInTheDocument();
});

it('shows the problem lines when dhcpd refuses', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ ok: false, problems: ['line 7: syntax error'] }));
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Run again' }));
	expect(await screen.findByText('line 7: syntax error')).toBeInTheDocument();
	expect(screen.queryByText('dhcpd -t passed')).toBeNull();
});

it('a test without an answer says so and can run again', async () => {
	vi.stubGlobal('fetch', async () => {
		throw new TypeError('Failed to fetch');
	});
	render(Page);
	expect(await screen.findByText(/check the connection/)).toBeInTheDocument();
	expect(await screen.findByRole('button', { name: 'Run again' })).toBeEnabled();
});

import { draft } from '../../../../lib/stores/draft';

it('tests again when the draft moves, and not when it was emptied', async () => {
	let runs = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.url.endsWith('/v1/draft/validate')) runs++;
		return Response.json({ ok: true, problems: [] });
	});
	draft.set({ changes: 1, warnings: 0, key: 'b/h1' });
	render(Page);
	await vi.waitFor(() => expect(runs).toBe(1));
	draft.set({ changes: 1, warnings: 0, key: 'b/h1' });
	draft.set({ changes: 2, warnings: 0, key: 'b/h2' });
	await vi.waitFor(() => expect(runs).toBe(2));
	draft.set({ changes: 0, warnings: 0, key: 'h2/h2' });
	expect(await screen.findByText('The draft has no changes.')).toBeInTheDocument();
	expect(screen.queryByText('dhcpd -t passed')).toBeNull();
	expect(runs).toBe(2);
});
