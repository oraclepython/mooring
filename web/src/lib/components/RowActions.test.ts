import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
import { clear } from '../stores/batch';
import RowActions from './RowActions.svelte';

beforeEach(() => clear());
const op = () => ({ method: 'DELETE' as const, path: '/v1/x' });
/** the text a sighted user reads on a button */
const seen = (b: HTMLElement) => {
	const c = b.cloneNode(true) as HTMLElement;
	c.querySelectorAll('.sr').forEach((e) => e.remove());
	return c.textContent;
};

it('shows Edit, Delete… and Add delete to batch in that order, without the name of the item', () => {
	render(RowActions, { what: 'statement ddns-updates on;', onedit: () => {}, ondelete: () => {}, queue: op });
	expect(screen.getAllByRole('button').map(seen)).toEqual(['Edit', 'Delete…', 'Add delete to batch']);
});

it('names the item for a screen reader', () => {
	render(RowActions, { what: 'routers', onedit: () => {}, ondelete: () => {}, queue: op });
	for (const name of ['Edit routers', 'Delete routers', 'Add delete to batch: routers']) expect(screen.getByRole('button', { name })).toBeVisible();
});

it('calls back, and marks only the delete as dangerous', async () => {
	const onedit = vi.fn();
	const ondelete = vi.fn();
	render(RowActions, { what: 'a', onedit, ondelete, queue: op });
	await fireEvent.click(screen.getByRole('button', { name: 'Edit a' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete a' }));
	expect(onedit).toHaveBeenCalledOnce();
	expect(ondelete).toHaveBeenCalledOnce();
	expect(screen.getAllByRole('button').map((b) => b.classList.contains('danger'))).toEqual([false, true, false]);
});

it('leaves out what a place does not offer', () => {
	render(RowActions, { ondelete: () => {} });
	expect(screen.getAllByRole('button')).toHaveLength(1);
	expect(screen.getByRole('button', { name: 'Delete…' })).toBeVisible();
});

it('disabled turns every button off; deleting turns only the delete off', async () => {
	const { rerender } = render(RowActions, { what: 'a', onedit: () => {}, ondelete: () => {}, queue: op, disabled: true });
	for (const b of screen.getAllByRole('button')) expect(b).toBeDisabled();
	await rerender({ disabled: false, deleting: true });
	expect(screen.getAllByRole('button').map((b) => (b as HTMLButtonElement).disabled)).toEqual([false, true, false]);
});
