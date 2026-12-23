import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import ZoneForm from './ZoneForm.svelte';
import { batch, clear, queue } from '../stores/batch';

const api = (keys: Response) =>
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/keys') return keys;
		if (req.method === 'POST' && u.pathname === '/v1/draft/batch/check') return Response.json({ step: 1, warnings: [] });
		return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"d1"' } });
	});
beforeEach(() => {
	clear();
	queue({ method: 'POST', path: '/v1/keys', body: { id: 'kid-1', name: 'e2e-key', algorithm: 'hmac-sha256' } });
});
afterEach(() => vi.unstubAllGlobals());

const mount = () => render(ZoneForm, { initial: null, applyLabel: 'Create in draft', onapply: async () => null, onqueue: (b: Record<string, unknown>) => ({ method: 'POST', path: '/v1/zones', body: b }) });

it('a key that is only in the batch is offered by name; Create in draft is off and Add to batch queues its id', async () => {
	api(Response.json({ keys: [{ id: 'kid-0', name: 'live-key' }] }));
	mount();
	expect(await screen.findByRole('option', { name: 'live-key' })).toBeInTheDocument();
	expect(screen.getByRole('option', { name: 'e2e-key (in the batch)' })).toBeInTheDocument();
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'z.example.test' } });
	await fireEvent.input(screen.getByLabelText('Primary'), { target: { value: '192.0.2.53' } });
	await fireEvent.change(screen.getByLabelText('Key'), { target: { value: 'kid-1' } });
	expect(screen.getByRole('button', { name: 'Create in draft' })).toBeDisabled();
	expect(screen.getByText('This key is only in the batch; add the zone to the batch too')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await waitFor(() => expect(get(batch)).toHaveLength(2));
	expect(get(batch)[1].body).toMatchObject({ key: 'kid-1' });
});

it('a failed key read is said', async () => {
	api(new Response(null, { status: 500 }));
	mount();
	expect(await screen.findByRole('alert')).toHaveTextContent('The keys could not be read');
});

it('a queued key whose step is removed keeps its name in the select', async () => {
	api(Response.json({ keys: [] }));
	mount();
	await screen.findByRole('option', { name: 'e2e-key (in the batch)' });
	await fireEvent.change(screen.getByLabelText('Key'), { target: { value: 'kid-1' } });
	clear();
	expect(await screen.findByRole('option', { name: 'e2e-key (no longer in the batch)' })).toBeInTheDocument();
	expect(screen.getByLabelText('Key')).toHaveValue('kid-1');
});

it('a key id that was never seen shows as the id', async () => {
	api(Response.json({ keys: [] }));
	render(ZoneForm, { initial: { name: 'z.example.test', primary: ['192.0.2.53'], key: 'kid-9' }, onapply: async () => null, onqueue: () => ({ method: 'PATCH' as const, path: '/v1/zones/z' }) });
	expect(await screen.findByRole('option', { name: 'kid-9' })).toBeInTheDocument();
});
