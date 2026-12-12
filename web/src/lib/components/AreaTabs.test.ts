import { render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
const st = vi.hoisted(() => ({ page: { url: new URL('http://x/network/leases') } }));
vi.mock('$app/state', () => st);
import AreaTabs from './AreaTabs.svelte';

it('shows the tabs of the current area with the active one marked', () => {
	render(AreaTabs);
	expect(screen.getAllByRole('link')).toHaveLength(5);
	expect(screen.getByRole('link', { name: 'Leases' })).toHaveAttribute('aria-current', 'page');
	expect(screen.getByRole('link', { name: 'Pools' })).not.toHaveAttribute('aria-current');
});
