import { render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import TypedField from './TypedField.svelte';

const r = (type: object, value = '') => render(TypedField, { type: type as never, value, label: 'F', onchange: vi.fn() });

it('uint 8 has max 255', () => {
	r({ kind: 'uint', bits: 8 });
	const i = screen.getByLabelText('F') as HTMLInputElement;
	expect(i.type).toBe('number');
	expect(i.max).toBe('255');
	expect(i.min).toBe('0');
});
it('int 16 has signed bounds', () => {
	r({ kind: 'int', bits: 16 });
	const i = screen.getByLabelText('F') as HTMLInputElement;
	expect(i.min).toBe('-32768');
	expect(i.max).toBe('32767');
});
it('enum shows its values and keeps an unknown current value', () => {
	r({ kind: 'enum', enum: ['a', 'b'] }, 'zzz');
	const s = screen.getByLabelText('F') as HTMLSelectElement;
	expect([...s.options].map((o) => o.value)).toEqual(['a', 'b', 'zzz']);
	expect(s.value).toBe('zzz');
});
it('flag keeps on', () => {
	r({ kind: 'flag' }, 'on');
	const s = screen.getByLabelText('F') as HTMLSelectElement;
	expect([...s.options].map((o) => o.value)).toEqual(['true', 'false', 'on']);
	expect(s.value).toBe('on');
});
it('none renders nothing', () => {
	const { container } = r({ kind: 'none' });
	expect(container.querySelector('input,select')).toBeNull();
});
it('other kinds are a mono text input; record shows its format', () => {
	r({ kind: 'record', format: 'string,uint8' });
	const i = screen.getByLabelText('F') as HTMLInputElement;
	expect(i.classList.contains('mono')).toBe(true);
	expect(i.title).toBe('string,uint8');
});
it('duration renders the duration input', () => {
	r({ kind: 'duration', infinite: true }, '3600');
	expect(screen.getByLabelText('F unit')).toBeInTheDocument();
	expect(screen.getByLabelText('infinite')).toBeInTheDocument();
});
