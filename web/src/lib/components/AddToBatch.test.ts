import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { batch, clear } from '../stores/batch';
import AddToBatch from './AddToBatch.svelte';

function mock(refuse = false, warnings: unknown[] = []) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const key = `${req.method} ${new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname}`;
		if (key === 'GET /v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (key === 'POST /v1/draft/batch/check') {
			if (refuse) return Response.json({ status: 422, title: 'Refused', errors: [{ path: 'operations[0]', code: 'x', message: 'bad range' }] }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } });
			const b = await req.json();
			return Response.json({ step: b.step, warnings });
		}
		return new Response(null, { status: 500 });
	});
}
beforeEach(() => {
	clear();
	mock();
});
afterEach(() => vi.unstubAllGlobals());

it('queues the op and shows the count', async () => {
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x', body: { a: 1 } }) });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(await screen.findByText('Added (1 in batch)')).toBeInTheDocument();
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/x', body: { a: 1 } }]);
});

it('disabled prop disables the button', () => {
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x' }), disabled: true });
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeDisabled();
});

it('a second click with an identical op does not queue a duplicate; a changed op does', async () => {
	let n = 1;
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x', body: { n } }) });
	const b = () => screen.getByRole('button', { name: /Add|Added/ });
	await fireEvent.click(b());
	await screen.findByText('Added (1 in batch)');
	expect(b()).not.toBeDisabled();
	await fireEvent.click(b());
	expect(get(batch)).toHaveLength(1);
	n = 2;
	await fireEvent.click(b());
	await screen.findByText('Added (2 in batch)');
	expect(get(batch)).toHaveLength(2);
});

it('a refusal shows the message beside the button and queues nothing', async () => {
	mock(true);
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x', body: {} }) });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(await screen.findByText(/bad range/)).toBeInTheDocument();
	expect(get(batch)).toEqual([]);
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeInTheDocument();
});

it('a drift warning is shown under the button', async () => {
	mock(false, [{ check: 'drift', subject: 's', message: 'live config drifted' }]);
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x', body: {} }) });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(await screen.findByText('drift: live config drifted')).toBeInTheDocument();
	expect(get(batch)).toHaveLength(1);
});

it('a lost connection shows the message and frees the button', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'GET') return Response.json({}, { headers: { ETag: '"d1"' } });
		throw new TypeError('Failed to fetch');
	});
	render(AddToBatch, { op: () => ({ method: 'POST', path: '/v1/x', body: {} }) });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(await screen.findByText(/nothing was queued/)).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled();
});

it('a label is the visible text, and gives way to the count once queued', async () => {
	render(AddToBatch, { label: 'Add delete to batch', op: () => ({ method: 'DELETE', path: '/v1/x' }) });
	await fireEvent.click(screen.getByText('Add delete to batch'));
	expect(await screen.findByRole('button', { name: 'Added (1 in batch)' })).toBeVisible();
});
