import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import FilterBar from './FilterBar.svelte';

const fields = [
	{ name: 'q', label: 'Search', kind: 'text' as const, placeholder: 'name or address' },
	{ name: 'state', label: 'State', kind: 'select' as const, options: [{ value: 'active', label: 'Active' }, { value: 'free', label: 'Free' }] }
];
const mk = (applied: Record<string, string> = {}) => {
	const onapply = vi.fn();
	render(FilterBar, { fields, applied, onapply });
	return onapply;
};

it('typing does not apply; Apply sends all values', async () => {
	const onapply = mk();
	await fireEvent.input(screen.getByPlaceholderText('name or address'), { target: { value: 'foo' } });
	expect(onapply).not.toHaveBeenCalled();
	await fireEvent.change(screen.getByLabelText('State'), { target: { value: 'free' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	expect(onapply).toHaveBeenCalledWith({ q: 'foo', state: 'free' });
});
it('Enter in a text field applies', async () => {
	const onapply = mk();
	const input = screen.getByPlaceholderText('name or address');
	await fireEvent.input(input, { target: { value: 'bar' } });
	await fireEvent.submit(input.closest('form')!);
	expect(onapply).toHaveBeenCalledWith({ q: 'bar' });
});
it('Reset applies an empty set', async () => {
	const onapply = mk({ q: 'x' });
	await fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
	expect(onapply).toHaveBeenCalledWith({});
});
it('one chip per applied filter; the chip cross removes just that key', async () => {
	const onapply = mk({ q: 'x', state: 'active' });
	expect(screen.getByText(/State: Active/)).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Remove filter Search' }));
	expect(onapply).toHaveBeenCalledWith({ state: 'active' });
});
it('shows "not applied" after a change', async () => {
	mk();
	expect(screen.queryByText('not applied')).toBeNull();
	await fireEvent.input(screen.getByPlaceholderText('name or address'), { target: { value: 'z' } });
	expect(screen.getByText('not applied')).toBeInTheDocument();
});
it('"not applied" is gone once the applied set catches up', async () => {
	const onapply = vi.fn();
	const { rerender } = render(FilterBar, { fields, applied: {}, onapply });
	await fireEvent.input(screen.getByPlaceholderText('name or address'), { target: { value: 'z' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await rerender({ fields, applied: { q: 'z' }, onapply });
	expect(screen.queryByText('not applied')).toBeNull();
});
