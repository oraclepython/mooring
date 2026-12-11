import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import Page from './+page.svelte';

afterEach(() => vi.unstubAllGlobals());
it('renders the heading and the list', async () => {
	vi.stubGlobal('fetch', async () =>
		Response.json({ items: [{ id: 'h1', deployment_id: 'd', revision_id: 'r', cause: 'deploy', by: 'manual', actor: 'tok', via: '', entity: 'host=1', kind: 'host', name: 'nas-01', mac: '', action: 'added', reason: '', time: '2026-12-10T10:00:00Z', ips: [], changes: [], before: null, after: null }], next: '' })
	);
	render(Page);
	expect(screen.getByRole('heading', { name: 'History' })).toBeInTheDocument();
	expect(await screen.findByText('nas-01')).toBeInTheDocument();
});
