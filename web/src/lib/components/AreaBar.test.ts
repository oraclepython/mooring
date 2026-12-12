import { render, screen } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
const st = vi.hoisted(() => ({ page: { url: new URL('http://x/reservations/abc') } }));
vi.mock('$app/state', () => st);
import AreaBar from './AreaBar.svelte';
import { batch, clear } from '../stores/batch';
import { unread } from '../stores/notifications';

beforeEach(() => {
	clear();
	unread.set(0);
});

it('one link per area, first tab as target, current area marked', () => {
	render(AreaBar);
	expect(screen.getAllByRole('link')).toHaveLength(6);
	expect(screen.getByRole('link', { name: /Network/ })).toHaveAttribute('href', '/network/subnets');
	expect(screen.getByRole('link', { name: /Overview/ })).toHaveAttribute('href', '/');
	expect(screen.getByRole('link', { name: /Network/ })).toHaveAttribute('aria-current', 'page');
	expect(screen.getByRole('link', { name: /Operations/ })).not.toHaveAttribute('aria-current');
});
it('badges: batch count on Operations, unread on Monitoring', () => {
	batch.set([{ method: 'POST', path: '/v1/x' }, { method: 'POST', path: '/v1/y' }]);
	unread.set(4);
	render(AreaBar);
	expect(screen.getByLabelText('2 in batch')).toBeInTheDocument();
	expect(screen.getByLabelText('4 unread')).toBeInTheDocument();
});
