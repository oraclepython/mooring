import { render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import Page from './+page.svelte';

it('lists revisions: short id, cause, summary', async () => {
	vi.stubGlobal('fetch', async () =>
		Response.json({
			revisions: [{ id: 'abcdef123456789', cause: 'deploy', summary: 'added host x', created_at: '2026-12-10T10:00:00Z' }],
			page: { total: 1, offset: 0, limit: null }
		})
	);
	render(Page);
	expect(await screen.findByText('abcdef12')).toBeInTheDocument();
	expect(screen.getByText('deploy')).toBeInTheDocument();
	expect(screen.getByText('added host x')).toBeInTheDocument();
});
