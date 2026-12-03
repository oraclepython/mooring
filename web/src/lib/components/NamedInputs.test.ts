import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { batch, clear } from '../stores/batch';
import DefForm from './DefForm.svelte';
import ZoneForm from './ZoneForm.svelte';

beforeEach(() => {
	clear();
	vi.stubGlobal('fetch', async () => Response.json({ keys: [{ name: 'k1' }] }));
});
afterEach(() => vi.unstubAllGlobals());

it('ZoneForm: a key name not in the list can be typed and is sent', async () => {
	render(ZoneForm, { initial: null, onapply: async () => null, onqueue: (body: Record<string, unknown>) => ({ method: 'POST' as const, path: '/v1/zones', body }) });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'z.example.' } });
	await fireEvent.input(screen.getByLabelText('Key'), { target: { value: 'newkey' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)[0].body).toEqual({ name: 'z.example.', key: 'newkey' });
});

it('DefForm: a space name not in the list can be typed and is sent', async () => {
	render(DefForm, { initial: null, spaces: ['a'], onapply: async () => null, onqueue: (body: Record<string, unknown>) => ({ method: 'POST' as const, path: '/v1/option-definitions', body }) });
	await fireEvent.input(screen.getByLabelText('Space'), { target: { value: 'newspace' } });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'opt' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect((get(batch)[0].body as any).space).toBe('newspace');
});
