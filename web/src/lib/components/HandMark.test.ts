import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import { fmtTime } from '../time';
import HandMark from './HandMark.svelte';

const at = '2026-12-12T10:00:00Z';
it('shows the chip for a reconcile change, with the title', () => {
	render(HandMark, { change: { revision: 'r1', cause: 'reconcile', at } });
	expect(screen.getByText('set by hand')).toBeVisible();
	expect(screen.getByTitle(`Reconciled from a hand edit of dhcpd.conf, revision r1, ${fmtTime(at)}`)).toBeTruthy();
});
it('links when href is given', () => {
	render(HandMark, { change: { revision: 'r1', cause: 'reconcile', at }, href: '/monitoring/history' });
	expect(screen.getByRole('link').getAttribute('href')).toBe('/monitoring/history');
});
it.each([[null], [undefined], [{ revision: 'r', cause: 'deploy', at }]])('renders nothing for %j', (change) => {
	const { container } = render(HandMark, { change });
	expect(container.textContent?.trim()).toBe('');
});
