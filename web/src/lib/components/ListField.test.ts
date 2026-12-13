import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import ListField from './ListField.svelte';

const of = { kind: 'ipv4' } as const;
it('starts with one empty item', () => {
	render(ListField, { of, items: [], label: 'L', onchange: vi.fn() });
	expect(screen.getByLabelText('L 1')).toBeInTheDocument();
});
it('add appends an empty item', async () => {
	const onchange = vi.fn();
	render(ListField, { of, items: ['10.0.0.1'], label: 'L', onchange });
	await fireEvent.click(screen.getByRole('button', { name: 'Add item to L' }));
	expect(onchange).toHaveBeenLastCalledWith(['10.0.0.1', '']);
});
it('edit emits the new array', async () => {
	const onchange = vi.fn();
	render(ListField, { of, items: ['10.0.0.1', '10.0.0.2'], label: 'L', onchange });
	await fireEvent.input(screen.getByLabelText('L 2'), { target: { value: '10.0.0.9' } });
	expect(onchange).toHaveBeenLastCalledWith(['10.0.0.1', '10.0.0.9']);
});
it('remove drops the item', async () => {
	const onchange = vi.fn();
	render(ListField, { of, items: ['a', 'b', 'c'], label: 'L', onchange });
	await fireEvent.click(screen.getByRole('button', { name: 'Remove item 2 of L' }));
	expect(onchange).toHaveBeenLastCalledWith(['a', 'c']);
});
