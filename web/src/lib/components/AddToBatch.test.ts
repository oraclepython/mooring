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
