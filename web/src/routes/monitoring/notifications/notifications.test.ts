import { render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './+page.svelte';

const note = (id: string, type: string, title: string, entity: string) => ({ id, type, severity: 'error', title, entity, detail: null, time: '2026-12-25T10:00:00Z', read_at: null });

it('a change-set notification links to its operation, others do not', async () => {
	vi.stubGlobal('fetch', async () =>
		Response.json({
			items: [
				note('1', 'change-set-failed', 'not deployed', 'op-1'),
				note('2', 'change-set-attention', 'staged only', 'op-2'),
				note('3', 'change-set-dns-left', 'records left', 'op-3'),
				note('4', 'dns-failed', 'something else', 'host=1')
			],
			page: { total: 4 },
			unread: 4
		}));
	render(Page);
	expect(await screen.findByRole('link', { name: 'not deployed' })).toHaveAttribute('href', '/operations/activity/op-1');
	expect(screen.getByRole('link', { name: 'staged only' })).toHaveAttribute('href', '/operations/activity/op-2');
	expect(screen.getByRole('link', { name: 'records left' })).toHaveAttribute('href', '/operations/activity/op-3');
	expect(screen.queryByRole('link', { name: 'something else' })).toBeNull();
});

it('the left-over work notification links to the Activity page', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ items: [note('1', 'engine-leftovers', 'work left over', '')], page: { total: 1 }, unread: 1 }));
	render(Page);
	expect(await screen.findByRole('link', { name: 'work left over' })).toHaveAttribute('href', '/operations/activity');
});
