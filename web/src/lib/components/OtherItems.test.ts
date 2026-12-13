import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import OtherItems from './OtherItems.svelte';

it('shows None when empty', () => {
	render(OtherItems, { items: [] });
	expect(screen.getByText('None')).toBeInTheDocument();
	expect(screen.getByText('Not edited by Mooring')).toBeInTheDocument();
});
it('lists kind and text', () => {
	render(OtherItems, { items: [{ kind: 'filename', text: 'pxe.0' }] });
	expect(screen.getByText('filename')).toBeInTheDocument();
	expect(screen.getByText('pxe.0')).toBeInTheDocument();
	expect(screen.queryByText('None')).toBeNull();
});
