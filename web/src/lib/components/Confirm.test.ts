import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import { tick } from 'svelte';
import Confirm from './Confirm.svelte';

it('focus goes to Cancel on mount', async () => {
	render(Confirm, { message: 'Sure?', onconfirm: () => {}, oncancel: () => {} });
	await tick();
	expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus();
});

it('Escape cancels', async () => {
	const oncancel = vi.fn();
	render(Confirm, { message: 'Sure?', onconfirm: () => {}, oncancel });
	await tick();
	await fireEvent.keyDown(screen.getByRole('button', { name: 'Cancel' }), { key: 'Escape' });
	expect(oncancel).toHaveBeenCalledOnce();
});

it('focus returns to the opener when it closes', async () => {
	const opener = document.createElement('button');
	document.body.append(opener);
	opener.focus();
	render(Confirm, { message: 'Sure?', onconfirm: () => {}, oncancel: () => {} });
	await tick();
	expect(opener).not.toHaveFocus();
	cleanup();
	expect(opener).toHaveFocus();
	opener.remove();
});
