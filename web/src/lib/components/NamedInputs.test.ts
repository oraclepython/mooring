import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { checked } from '../testing';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { batch, clear } from '../stores/batch';
import DefForm from './DefForm.svelte';
import ZoneForm from './ZoneForm.svelte';

beforeEach(() => {
	clear();
	vi.stubGlobal('fetch', async (req: Request) =>
		req.method === 'POST' ? Response.json({ step: (await req.json()).step, warnings: [] }) : new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname === '/v1/draft' ? Response.json({}, { headers: { ETag: '"d1"' } }) : Response.json({ keys: [{ id: 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8350', name: 'k1' }] }));
});
afterEach(() => vi.unstubAllGlobals());

it('ZoneForm: the key select sends the key id, not the name', async () => {
	render(ZoneForm, { initial: null, onapply: async () => null, onqueue: (body: Record<string, unknown>) => ({ method: 'POST' as const, path: '/v1/zones', body }) });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'z.example.' } });
	const sel = screen.getByLabelText('Key') as HTMLSelectElement;
	await vi.waitFor(() => expect([...sel.options].map((o) => [o.value, o.textContent])).toEqual([['', '(none)'], ['key=01a2421f-1f6d-7173-ac8f-e711a9bf8350', 'k1']]));
	await fireEvent.change(sel, { target: { value: 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8350' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ name: 'z.example.', key: 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8350' });
});

it('DefForm: a space name not in the list can be typed and is sent', async () => {
	render(DefForm, { initial: null, spaces: ['a'], onapply: async () => null, onqueue: (body: Record<string, unknown>) => ({ method: 'POST' as const, path: '/v1/option-definitions', body }) });
	await fireEvent.input(screen.getByLabelText('Space'), { target: { value: 'newspace' } });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'opt' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect((get(batch)[0].body as any).space).toBe('newspace');
});
