import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import Pager from './Pager.svelte';

it('shows the range and calls onpage / onsize', async () => {
	const onpage = vi.fn();
	const onsize = vi.fn();
	render(Pager, { total: 60, offset: 25, limit: 25, onpage, onsize });
	expect(screen.getByText('26–50 of 60')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(onpage).toHaveBeenLastCalledWith(50);
	await fireEvent.click(screen.getByRole('button', { name: 'Prev' }));
	expect(onpage).toHaveBeenLastCalledWith(0);
	await fireEvent.change(screen.getByLabelText('Per page'), { target: { value: '50' } });
	expect(onsize).toHaveBeenCalledWith(50);
});
it('disables Prev at the start and Next at the end', () => {
	render(Pager, { total: 10, offset: 0, limit: 25, onpage: vi.fn(), onsize: vi.fn() });
	expect(screen.getByText('1–10 of 10')).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Prev' })).toBeDisabled();
	expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
});
it('empty list', () => {
	render(Pager, { total: 0, offset: 0, limit: 25, onpage: vi.fn(), onsize: vi.fn() });
	expect(screen.getByText('0–0 of 0')).toBeInTheDocument();
});
it('a limit outside sizes is added so the select is not blank', () => {
	render(Pager, { total: 100, offset: 0, limit: 30, onpage: vi.fn(), onsize: vi.fn() });
	const s = screen.getByLabelText('Per page') as HTMLSelectElement;
	expect(s.value).toBe('30');
	expect([...s.options].map((o) => o.value)).toEqual(['10', '25', '30', '50', '100', '200']);
});
it('offers 10 and 200 among the default sizes', () => {
	render(Pager, { total: 100, offset: 0, limit: 25, onpage: vi.fn(), onsize: vi.fn() });
	const values = Array.from((screen.getByLabelText('Per page') as HTMLSelectElement).options).map((o) => o.value);
	expect(values).toEqual(['10', '25', '50', '100', '200']);
});
