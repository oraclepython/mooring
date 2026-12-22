import { render, screen } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import { expect, it } from 'vitest';
import Card from './Card.svelte';
import StatusChip from './StatusChip.svelte';

const body = createRawSnippet(() => ({ render: () => '<p>inside</p>' }));

it('Card shows title, body and the arrow link when href is given', () => {
	render(Card, { title: 'Drift', href: '/operations/drift', children: body });
	expect(screen.getByText('Drift')).toBeInTheDocument();
	expect(screen.getByText('inside')).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Open Drift' })).toHaveAttribute('href', '/operations/drift');
});
it('Card without href has no link', () => {
	render(Card, { title: 'X', children: body });
	expect(screen.queryByRole('link')).toBeNull();
});
it('StatusChip renders its text with the tone class', () => {
	render(StatusChip, { tone: 'warn', children: createRawSnippet(() => ({ render: () => '<span>careful</span>' })) });
	expect(screen.getByText('careful').parentElement).toHaveClass('chip', 'warn');
});
it('Card content does not take the layout class of the app', () => {
	const { container } = render(Card, { title: 'X', children: body });
	expect(container.querySelector('.body')).toBeNull();
});
