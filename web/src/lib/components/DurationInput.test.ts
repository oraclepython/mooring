import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import DurationInput from './DurationInput.svelte';

it('shows the largest exact unit', () => {
	const { unmount } = render(DurationInput, { value: '86400', label: 'Lease', onchange: vi.fn() });
	expect((screen.getByLabelText('Lease') as HTMLInputElement).value).toBe('1');
	expect((screen.getByLabelText('Lease unit') as HTMLSelectElement).value).toBe('days');
	unmount();
	render(DurationInput, { value: '5400', label: 'Lease', onchange: vi.fn() });
	expect((screen.getByLabelText('Lease') as HTMLInputElement).value).toBe('90');
	expect((screen.getByLabelText('Lease unit') as HTMLSelectElement).value).toBe('minutes');
});
it('61 is seconds, 0 is 0 seconds', () => {
	const { unmount } = render(DurationInput, { value: '61', label: 'L', onchange: vi.fn() });
	expect((screen.getByLabelText('L unit') as HTMLSelectElement).value).toBe('seconds');
	unmount();
	render(DurationInput, { value: '0', label: 'L', onchange: vi.fn() });
	expect((screen.getByLabelText('L') as HTMLInputElement).value).toBe('0');
	expect((screen.getByLabelText('L unit') as HTMLSelectElement).value).toBe('seconds');
});
it('changing the unit to hours with 2 emits 7200', async () => {
	const onchange = vi.fn();
	render(DurationInput, { value: '120', label: 'L', onchange });
	await fireEvent.input(screen.getByLabelText('L'), { target: { value: '2' } });
	await fireEvent.change(screen.getByLabelText('L unit'), { target: { value: 'hours' } });
	expect(onchange).toHaveBeenLastCalledWith('7200');
});
it('the infinite checkbox emits infinite and disables the number', async () => {
	const onchange = vi.fn();
	render(DurationInput, { value: '60', label: 'L', infinite: true, onchange });
	await fireEvent.click(screen.getByLabelText('infinite'));
	expect(onchange).toHaveBeenLastCalledWith('infinite');
	expect(screen.getByLabelText('L')).toBeDisabled();
	expect(screen.getByLabelText('L unit')).toBeDisabled();
});
it('an empty value shows an empty number and emits nothing until typed', async () => {
	const onchange = vi.fn();
	render(DurationInput, { value: '', label: 'L', onchange });
	expect((screen.getByLabelText('L') as HTMLInputElement).value).toBe('');
	expect((screen.getByLabelText('L unit') as HTMLSelectElement).value).toBe('seconds');
	await fireEvent.change(screen.getByLabelText('L unit'), { target: { value: 'hours' } });
	expect(onchange).not.toHaveBeenCalled();
});
it('follows a new value prop', async () => {
	const { rerender } = render(DurationInput, { value: '7200', label: 'L', onchange: vi.fn() });
	expect((screen.getByLabelText('L') as HTMLInputElement).value).toBe('2');
	expect((screen.getByLabelText('L unit') as HTMLSelectElement).value).toBe('hours');
	await rerender({ value: '86400', label: 'L', onchange: vi.fn() });
	expect((screen.getByLabelText('L') as HTMLInputElement).value).toBe('1');
	expect((screen.getByLabelText('L unit') as HTMLSelectElement).value).toBe('days');
});
