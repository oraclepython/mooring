import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import KeyForm from './KeyForm.svelte';
import { batch, clear } from '../stores/batch';
import { forgetSecrets, hold } from '../stores/secrets';

const SECRET = 'ZXhhbXBsZS1vbmx5';
const stubApi = () =>
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (req.method === 'POST' && u.pathname === '/v1/draft/batch/check') return Response.json({ step: 0, warnings: [] });
		return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"d1"' } });
	});
beforeEach(() => {
	clear();
	forgetSecrets();
	stubApi();
});
afterEach(() => vi.unstubAllGlobals());

const create = (body: Record<string, unknown>) => ({ method: 'POST' as const, path: '/v1/keys', body: { id: 'k1', ...body } });
const key = { id: 'k1', name: 'old', algorithm: 'hmac-sha256', parent: 'global', comments: [] } as never;

it('the secret input is not offered to password managers', () => {
	render(KeyForm, { initial: null, onapply: async () => null, onqueue: () => ({ method: 'POST', path: '/v1/keys' }) });
	expect(screen.getByLabelText('Secret')).toHaveAttribute('autocomplete', 'new-password');
});

it('a create with a secret can be queued; the field is empty after and a second click queues nothing', async () => {
	render(KeyForm, { initial: null, onapply: async () => null, onqueue: create });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'k' } });
	await fireEvent.input(screen.getByLabelText('Secret'), { target: { value: SECRET } });
	expect(screen.getByText(/kept in this tab's memory only/)).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await waitFor(() => expect(get(batch)).toHaveLength(1));
	expect(JSON.stringify(get(batch))).not.toContain(SECRET);
	expect(get(batch)[0].secretRef).toBeTruthy();
	expect(screen.getByLabelText('Secret')).toHaveValue('');
	const again = await screen.findByRole('button', { name: /^Added/ });
	expect(again).toBeDisabled();
	await fireEvent.click(again);
	expect(get(batch)).toHaveLength(1);
});

it('a step whose secret was lost needs it typed again', async () => {
	const step = { n: 0, op: { method: 'PATCH' as const, path: '/v1/keys/k1', body: {}, secretRef: 'a'.repeat(32) }, form: '/config/keys/k1' };
	render(KeyForm, { initial: key, step, onapply: async () => null, onqueue: () => step.op });
	expect(screen.getByText(/The secret of this step was not kept/)).toBeVisible();
	const update = screen.getByRole('button', { name: 'Update step' });
	expect(update).toBeDisabled();
	await fireEvent.input(screen.getByLabelText('Secret'), { target: { value: SECRET } });
	expect(update).toBeEnabled();
});

it('a step whose secret is held can change the name', async () => {
	const held = hold({ method: 'PATCH', path: '/v1/keys/k1', body: { secret: SECRET } });
	const step = { n: 0, op: held, form: '/config/keys/k1' };
	render(KeyForm, { initial: key, step, onapply: async () => null, onqueue: () => step.op });
	expect(screen.getByText(/typed before is kept in this tab/)).toBeVisible();
	const update = screen.getByRole('button', { name: 'Update step' });
	expect(update).toBeDisabled();
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'new' } });
	expect(update).toBeEnabled();
});
