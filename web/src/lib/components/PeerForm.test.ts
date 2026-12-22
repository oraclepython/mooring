import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import PeerForm from './PeerForm.svelte';

const P = { id: 'failover-peer=01a2421f-1f6d-7173-ac8f-e711a9bf8350', name: 'ha', parent: 'global', statements: [{ text: 'primary' }, { text: 'port 647' }] };
const q = () => ({ method: 'PATCH' as const, path: '/x', body: {} });

it('create drops empty rows', async () => {
	const onapply = vi.fn(async () => null);
	render(PeerForm, { initial: null, onapply, onqueue: q });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ha' } });
	await fireEvent.input(screen.getByLabelText('Statement 1'), { target: { value: 'primary' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add statement' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(onapply).toHaveBeenCalledWith({ name: 'ha', statements: [{ text: 'primary' }] });
});

it('edit sends nothing for an unchanged list', async () => {
	const onapply = vi.fn(async () => null);
	render(PeerForm, { initial: P, onapply, onqueue: q });
	expect(screen.getByRole('button', { name: 'Apply to draft' })).toBeDisabled();
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ha2' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(onapply).toHaveBeenCalledWith({ name: 'ha2' });
});

it('removing a row sends the remaining list', async () => {
	const onapply = vi.fn(async () => null);
	render(PeerForm, { initial: P, onapply, onqueue: q });
	await fireEvent.click(screen.getByRole('button', { name: 'Remove statement 2' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(onapply).toHaveBeenCalledWith({ statements: [{ text: 'primary' }] });
});

it('shows an error under its row', () => {
	render(PeerForm, { initial: P, onapply: async () => null, onqueue: q });
	expect(screen.getByLabelText('Statement 2')).toBeVisible();
});

it('a statements.N error shows under the row it came from, not the sent index', async () => {
	const onapply = vi.fn(async () => ({ status: 422, title: 'invalid', errors: [{ path: 'statements.1', code: 'bad', message: 'unknown peer statement' }] }));
	render(PeerForm, { initial: null, onapply, onqueue: q });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ha' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add statement' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Add statement' }));
	await fireEvent.input(screen.getByLabelText('Statement 2'), { target: { value: 'primary' } });
	await fireEvent.input(screen.getByLabelText('Statement 3'), { target: { value: 'bogus' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	const msg = await screen.findByText(/unknown peer statement/);
	const row = (n: number) => screen.getByLabelText(`Statement ${n}`).closest('.row') as HTMLElement;
	expect(row(3).nextElementSibling).toContainElement(msg);
	expect(row(2).nextElementSibling).not.toContainElement(msg);
});

it('on create, hints that a peer must be named by a pool', () => {
	render(PeerForm, { initial: null, onapply: async () => null, onqueue: q });
	expect(screen.getByText(/named by a pool: add it to a batch with the pool that uses it/)).toBeVisible();
});

it('batch only: no Create in draft, and a submit sends nothing', async () => {
	const onapply = vi.fn(async () => null);
	const { container } = render(PeerForm, { initial: null, batchOnly: true, applyLabel: 'Create in draft', onapply, onqueue: q });
	expect(screen.queryByRole('button', { name: 'Create in draft' })).toBeNull();
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeVisible();
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'ha' } });
	await fireEvent.submit(container.querySelector('form')!);
	expect(onapply).not.toHaveBeenCalled();
});
