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
