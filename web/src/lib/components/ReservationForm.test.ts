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

const addBatch = async () => {
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	return get(batch)[0].body as any;
};

it('create: DNS hostname is empty with a hint and sent only when typed', async () => {
	render(ReservationForm, { initial: null, onapply: async () => null, onqueue });
	expect((screen.getByLabelText('DNS hostname') as HTMLInputElement).value).toBe('');
	expect(screen.getByText('defaults to the name')).toBeTruthy();
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'n1' } });
	await fireEvent.input(screen.getByLabelText('MAC address'), { target: { value: 'aa:bb:cc:dd:ee:01' } });
	expect('ddns_hostname' in (await addBatch())).toBe(false);
});

it('create: a typed DNS hostname is sent', async () => {
	render(ReservationForm, { initial: null, onapply: async () => null, onqueue });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'n1' } });
	await fireEvent.input(screen.getByLabelText('DNS hostname'), { target: { value: 'dns1' } });
	expect((await addBatch()).ddns_hostname).toBe('dns1');
});

const dinit = { name: 'h', mac: 'aa:bb:cc:dd:ee:ff', parent: 'global', ddns_hostname: 'h' } as any;

it('edit: renaming only sends no ddns_hostname', async () => {
	render(ReservationForm, { initial: dinit, onapply: async () => null, onqueue });
	expect((screen.getByLabelText('DNS hostname') as HTMLInputElement).value).toBe('h');
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'h2' } });
	const b = await addBatch();
	expect(b.name).toBe('h2');
	expect('ddns_hostname' in b).toBe(false);
});

it('edit: changing and clearing the DNS hostname', async () => {
	render(ReservationForm, { initial: dinit, onapply: async () => null, onqueue });
	await fireEvent.input(screen.getByLabelText('DNS hostname'), { target: { value: 'x' } });
	expect((await addBatch()).ddns_hostname).toBe('x');
});

it('edit: clearing the DNS hostname sends null', async () => {
	render(ReservationForm, { initial: dinit, onapply: async () => null, onqueue });
	await fireEvent.input(screen.getByLabelText('DNS hostname'), { target: { value: '' } });
	expect((await addBatch()).ddns_hostname).toBeNull();
});

it('edit: an expression hostname is read-only text and never sent', async () => {
	const initial = { ...dinit, ddns_hostname: { expression: 'concat("a", "b")' } };
	render(ReservationForm, { initial, onapply: async () => null, onqueue });
	expect(screen.queryByRole('textbox', { name: 'DNS hostname' })).toBeNull();
	expect(screen.getByText('concat("a", "b")')).toBeTruthy();
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'h2' } });
	const b = await addBatch();
	expect(b.name).toBe('h2');
	expect('ddns_hostname' in b).toBe(false);
});

const outside = { check: 'S-host-outside', subject: 'Global/Host(tv)#0', severity: 'error', message: 'fixed address 192.168.3.25 is in none of the declared subnets (192.168.30.0/24)' };
it('an address in no subnet is reported once, at the address field (#171)', async () => {
	render(ReservationForm, { initial: null, onapply: async () => ({ status: 422, title: 'Unprocessable Entity', findings: [outside] }) as any, onqueue });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'tv' } });
	await fireEvent.submit(screen.getByLabelText('Name').closest('form')!);
	const alert = await screen.findByRole('alert');
	expect(alert).toHaveTextContent('S-host-outside: fixed address 192.168.3.25 is in none of the declared subnets');
	expect(alert.closest('.field')).toContainElement(screen.getByLabelText('Fixed addresses'));
});

it('with another finding beside it, all findings are shown together', async () => {
	const other = { ...outside, check: 'S-dup-mac', message: 'the MAC is used twice' };
	render(ReservationForm, { initial: null, onapply: async () => ({ status: 422, title: 'Unprocessable Entity', findings: [outside, other] }) as any, onqueue });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'tv' } });
	await fireEvent.submit(screen.getByLabelText('Name').closest('form')!);
	expect(await screen.findAllByRole('alert')).toHaveLength(2);
});
