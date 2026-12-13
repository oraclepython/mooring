import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import GroupForm from './GroupForm.svelte';

const G = { id: 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8330', name: 'kids', parent: 'global', options: [], statements: [], members: [] };

it('create sends name and parent when filled', async () => {
	const onapply = vi.fn(async () => null);
	render(GroupForm, { initial: null, onapply, onqueue: () => ({ method: 'POST', path: '/v1/groups', body: {} }) });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'iot' } });
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'global' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(onapply).toHaveBeenCalledWith({ name: 'iot', parent: 'global' });
});

it('create omits an empty name and parent', async () => {
	const onapply = vi.fn(async () => null);
	render(GroupForm, { initial: null, onapply, onqueue: () => ({ method: 'POST', path: '/v1/groups', body: {} }) });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(onapply).toHaveBeenCalledWith({});
});

it('edit shows the name as text and sends only a changed parent', async () => {
	const onapply = vi.fn(async () => null);
	render(GroupForm, { initial: G, onapply, onqueue: () => ({ method: 'PATCH', path: '/x', body: {} }) });
	expect(screen.queryByLabelText('Name')).toBeNull();
	expect(screen.getByText('kids')).toBeVisible();
	const apply = screen.getByRole('button', { name: 'Apply to draft' });
	expect(apply).toBeDisabled();
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310' } });
	await fireEvent.click(apply);
	expect(onapply).toHaveBeenCalledWith({ parent: 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310' });
});

it('an anonymous group says so', () => {
	render(GroupForm, { initial: { ...G, name: '' }, onapply: async () => null, onqueue: () => ({ method: 'PATCH', path: '/x', body: {} }) });
	expect(screen.getByText('(anonymous)')).toBeVisible();
});
