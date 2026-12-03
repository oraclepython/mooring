import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { beforeEach, expect, it } from 'vitest';
import { batch, clear } from '../stores/batch';
import AddToBatch from './AddToBatch.svelte';

beforeEach(() => clear());

it('queues the op and shows the count', async () => {
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x', body: { a: 1 } }) });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/x', body: { a: 1 } }]);
	expect(screen.getByText('Added (1 in batch)')).toBeInTheDocument();
});

it('disabled prop disables the button', () => {
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x' }), disabled: true });
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeDisabled();
});

it('a second click with an identical op does not queue a duplicate; a changed op does', async () => {
	let n = 1;
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x', body: { n } }) });
	const b = () => screen.getByRole('button', { name: /Add|Added/ });
	await fireEvent.click(b());
	expect(b()).not.toBeDisabled();
	await fireEvent.click(b());
	expect(get(batch)).toHaveLength(1);
	n = 2;
	await fireEvent.click(b());
	expect(get(batch)).toHaveLength(2);
});
