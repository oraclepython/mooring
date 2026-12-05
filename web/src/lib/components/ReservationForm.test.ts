import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { checked, stubCheck } from '../testing';
import { afterEach, beforeEach, expect, it , vi } from 'vitest';
import { batch, clear } from '../stores/batch';
import ReservationForm from './ReservationForm.svelte';

beforeEach(() => {
	clear();
	stubCheck();
});
afterEach(() => vi.unstubAllGlobals());
const onqueue = (body: Record<string, unknown>) => ({ method: 'PATCH' as const, path: '/v1/reservations/h', body });

it('create: Other hardware sends hardware only, no mac', async () => {
	render(ReservationForm, { initial: null, onapply: async () => null, onqueue });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'tr1' } });
	await fireEvent.click(screen.getByLabelText('Other hardware'));
	await fireEvent.change(screen.getByLabelText('Hardware type'), { target: { value: 'token-ring' } });
	await fireEvent.input(screen.getByLabelText('Hardware address'), { target: { value: '00:11:22:33:44:55' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ name: 'tr1', hardware: { type: 'token-ring', address: '00:11:22:33:44:55' } });
});

it('edit ethernet to fddi sends hardware and no mac', async () => {
	const initial = { name: 'h', mac: 'aa:bb:cc:dd:ee:ff', parent: 'global' } as any;
	render(ReservationForm, { initial, onapply: async () => null, onqueue });
	await fireEvent.click(screen.getByLabelText('Other hardware'));
	await fireEvent.change(screen.getByLabelText('Hardware type'), { target: { value: 'fddi' } });
	await fireEvent.input(screen.getByLabelText('Hardware address'), { target: { value: '01:02:03:04:05:06' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	const b = get(batch)[0].body as any;
	expect(b.hardware).toEqual({ type: 'fddi', address: '01:02:03:04:05:06' });
	expect('mac' in b).toBe(false);
});

it('edit fddi to MAC sends mac and no hardware', async () => {
	const initial = { name: 'h', hardware: { type: 'fddi', address: '01:02:03:04:05:06' }, parent: 'global' } as any;
	render(ReservationForm, { initial, onapply: async () => null, onqueue });
	await fireEvent.click(screen.getByLabelText('MAC'));
	await fireEvent.input(screen.getByLabelText('MAC address'), { target: { value: 'aa:bb:cc:dd:ee:ff' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	const b = get(batch)[0].body as any;
	expect(b.mac).toBe('aa:bb:cc:dd:ee:ff');
	expect('hardware' in b).toBe(false);
});
