import { render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import KeyForm from './KeyForm.svelte';

it('the secret input is not offered to password managers', () => {
	render(KeyForm, { initial: null, onapply: async () => null, onqueue: () => ({ method: 'POST', path: '/v1/keys' }) });
	expect(screen.getByLabelText('Secret')).toHaveAttribute('autocomplete', 'new-password');
});
