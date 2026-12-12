import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import Tabs from './Tabs.svelte';

it('marks the active tab and shows counts', () => {
	render(Tabs, { items: [{ label: 'A', href: '/a', count: 3 }, { label: 'B', href: '/b' }], active: '/a' });
	expect(screen.getByRole('link', { name: /^A/ })).toHaveAttribute('aria-current', 'page');
	expect(screen.getByRole('link', { name: 'B' })).not.toHaveAttribute('aria-current');
	expect(screen.getByText('3')).toBeInTheDocument();
});
