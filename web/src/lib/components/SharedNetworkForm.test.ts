import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import SharedNetworkForm from './SharedNetworkForm.svelte';

const q = () => ({ method: 'PATCH' as const, path: '/x', body: {} });

it('batch only: no Create in draft, and a submit sends nothing', async () => {
	const onapply = vi.fn(async () => null);
	const { container } = render(SharedNetworkForm, { initial: null, batchOnly: true, applyLabel: 'Create in draft', onapply, onqueue: q });
	expect(screen.queryByRole('button', { name: 'Create in draft' })).toBeNull();
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeVisible();
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'sn' } });
	await fireEvent.submit(container.querySelector('form')!);
	expect(onapply).not.toHaveBeenCalled();
});
