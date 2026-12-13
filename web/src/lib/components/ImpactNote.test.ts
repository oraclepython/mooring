import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import ImpactNote from './ImpactNote.svelte';

it('renders the note', () => {
	render(ImpactNote, { note: 'Leases last ten minutes.' });
	expect(screen.getByText('Leases last ten minutes.')).toBeVisible();
});
it('renders nothing without a note', () => {
	const { container } = render(ImpactNote, { note: undefined });
	expect(container.querySelector('.impact')).toBeNull();
});
