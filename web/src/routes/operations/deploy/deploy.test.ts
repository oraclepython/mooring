import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import Page from './+page.svelte';

function stub(deployAnswer: () => Response) {
	const deploys: (string | null)[] = [];
	let release: () => void = () => {};
	const gate = new Promise<void>((r) => (release = r));
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '+a', semantic: [] });
		if (u.pathname === '/v1/draft/validate') return Response.json({ ok: true, problems: [] });
		if (u.pathname === '/v1/draft')
			return Response.json(
				{ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [{ check: 'W1', subject: 's', severity: 'warning', message: 'careful' }], pre_existing: [] },
				{ headers: { ETag: '"h1"' } }
			);
		if (u.pathname === '/v1/deployments' && req.method === 'POST') {
			deploys.push(req.headers.get('If-Match'));
			await gate;
			return deployAnswer();
		}
		return new Response(null, { status: 500 });
	});
	return { deploys, release };
}

it('two clicks send one request, the button is disabled while pending, applied shows the backup', async () => {
	const s = stub(() =>
		Response.json(
			{ id: 'd1', revision_id: 'r1', status: 'applied', rendered_sha256: 'x', backup: 'dhcpd.conf.bak-1', problems: [], started: '2026-12-03T10:00:00Z' },
			{ status: 201 }
		)
	);
	render(Page);
	expect(await screen.findByText('dhcpd -t passed')).toBeInTheDocument();
	expect(screen.getByText(/careful/)).toBeInTheDocument();
	const btn = screen.getByRole('button', { name: 'Deploy now' });
	await fireEvent.click(btn);
	await fireEvent.click(btn);
	expect(btn).toBeDisabled();
	s.release();
	expect(await screen.findByText('Applied')).toBeInTheDocument();
	expect(screen.getByText(/dhcpd\.conf\.bak-1/)).toBeInTheDocument();
	expect(s.deploys).toEqual(['"h1"']);
});

it('a failed-at-test problem shows the step and message, never Applied', async () => {
	const s = stub(() =>
		Response.json(
			{ status: 422, title: 'deployment failed', step: 'test', deployment_status: 'failed', errors: [{ code: 'test_failed', message: 'dhcpd -t refused the file' }], problems: ['line 3: bad'] },
			{ status: 422, headers: { 'Content-Type': 'application/problem+json' } }
		)
	);
	render(Page);
	await screen.findByText('dhcpd -t passed');
	await fireEvent.click(screen.getByRole('button', { name: 'Deploy now' }));
	s.release();
	expect(await screen.findByText(/Failed at step test/)).toBeInTheDocument();
	expect(screen.getByText(/dhcpd -t refused the file/)).toBeInTheDocument();
	expect(screen.getByText(/line 3: bad/)).toBeInTheDocument();
	expect(screen.queryByText('Applied')).toBeNull();
});

function stubValidate(validate: () => Promise<Response>, deploy?: () => Promise<Response>) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '+a', semantic: [] });
		if (u.pathname === '/v1/draft/validate') return validate();
		if (u.pathname === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h1"' } });
		if (u.pathname === '/v1/deployments' && req.method === 'POST' && deploy) return deploy();
		return new Response(null, { status: 500 });
	});
}

it('Deploy now is disabled and says Testing... while validate is pending, enabled when ok', async () => {
	let release: () => void = () => {};
	const gate = new Promise<void>((r) => (release = r));
	stubValidate(async () => {
		await gate;
		return Response.json({ ok: true, problems: [] });
	});
	render(Page);
	const btn = await screen.findByRole('button', { name: 'Testing…' });
	expect(btn).toBeDisabled();
	release();
	expect(await screen.findByRole('button', { name: 'Deploy now' })).toBeEnabled();
});

it('Deploy now stays disabled when validate says ok false', async () => {
	stubValidate(async () => Response.json({ ok: false, problems: ['line 3: bad'] }));
	render(Page);
	expect(await screen.findByText('dhcpd -t failed')).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Deploy now' })).toBeDisabled();
});

it('validate findings are listed above dhcpd problems', async () => {
	stubValidate(async () =>
		Response.json({
			ok: true,
			problems: [],
			findings: [{ id: 'host=1', check: 'S-host-scope', subject: 'Host(h)/FixedAddress#0[0]', severity: 'error', message: 'host h is declared in subnet 10.0.0.0/24 but its fixed address 10.9.0.5 is not in that subnet' }]
		})
	);
	render(Page);
	expect(await screen.findByText('Errors in the draft')).toBeInTheDocument();
	expect(screen.getByText(/S-host-scope/)).toBeInTheDocument();
	expect(screen.getByText(/host h is declared in subnet 10.0.0.0\/24/)).toBeInTheDocument();
});

it('a lost answer is reported and the button stays locked', async () => {
	stubValidate(
		async () => Response.json({ ok: true, problems: [] }),
		async () => {
			throw new TypeError('network');
		}
	);
	render(Page);
	const btn = await screen.findByRole('button', { name: 'Deploy now' });
	await waitFor(() => expect(btn).toBeEnabled());
	await fireEvent.click(btn);
	expect(await screen.findByText(/No answer from the API/)).toBeInTheDocument();
	expect(screen.getByText(/may or may not have run/)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Deployments' })).toHaveAttribute('href', '/operations/deployments');
	expect(screen.queryByRole('button', { name: 'Deploy now' })).toBeNull();
});

it('a failed ETag read is a normal problem, not a lost answer', async () => {
	let draftGets = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '+a', semantic: [] });
		if (u.pathname === '/v1/draft/validate') return Response.json({ ok: true, problems: [] });
		if (u.pathname === '/v1/draft') {
			draftGets++;
			if (draftGets > 1) throw new TypeError('network');
			return Response.json({ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h1"' } });
		}
		return new Response(null, { status: 500 });
	});
	render(Page);
	const btn = await screen.findByRole('button', { name: 'Deploy now' });
	await waitFor(() => expect(btn).toBeEnabled());
	await fireEvent.click(btn);
	expect(await screen.findByText(/ETag could not be read/)).toBeInTheDocument();
	expect(screen.queryByText(/may or may not have run/)).toBeNull();
});

it('after a 412 a Back button returns to the confirmation with a fresh test', async () => {
	let validates = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '+a', semantic: [] });
		if (u.pathname === '/v1/draft/validate') {
			validates++;
			return Response.json({ ok: true, problems: [] });
		}
		if (u.pathname === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h1"' } });
		if (u.pathname === '/v1/deployments' && req.method === 'POST')
			return Response.json({ status: 412, title: 'precondition failed' }, { status: 412, headers: { 'Content-Type': 'application/problem+json' } });
		return new Response(null, { status: 500 });
	});
	render(Page);
	const btn = await screen.findByRole('button', { name: 'Deploy now' });
	await waitFor(() => expect(btn).toBeEnabled());
	await fireEvent.click(btn);
	await fireEvent.click(await screen.findByRole('button', { name: 'Back' }));
	expect(await screen.findByRole('button', { name: 'Deploy now' })).toBeInTheDocument();
	await waitFor(() => expect(validates).toBe(2));
});

import { get } from 'svelte/store';
import { onDeployResult, onDeployStep, operation } from '../../../lib/stores/operations';

function stub202() {
	const headers: (string | null)[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '+a', semantic: [] });
		if (u.pathname === '/v1/draft/validate') return Response.json({ ok: true, problems: [] });
		if (u.pathname === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h1"' } });
		if (u.pathname === '/v1/deployments' && req.method === 'POST') {
			headers.push(req.headers.get('Prefer'));
			return Response.json({ id: 'd9', revision_id: 'r', status: 'running', rendered_sha256: 'x', problems: [], started: '2026-12-03T10:00:00Z' }, { status: 202 });
		}
		return Response.json({});
	});
	return headers;
}

async function start() {
	operation.set(null);
	const prefer = stub202();
	render(Page);
	const btn = await screen.findByRole('button', { name: 'Deploy now' });
	await waitFor(() => expect(btn).toBeEnabled());
	await fireEvent.click(btn);
	await waitFor(() => expect(get(operation)?.id).toBe('d9'));
	return prefer;
}

it('a 202 shows the console; deploy-step events become rows; a 201 result shows the deployment', async () => {
	const prefer = await start();
	expect(prefer).toEqual(['respond-async']);
	onDeployStep({ id: 'd9', kind: 'deployment', step: 'test', state: 'ok', at: '2026-12-03T10:00:01Z' });
	onDeployStep({ id: 'd9', kind: 'deployment', step: 'backup', state: 'start', at: '2026-12-03T10:00:02Z' });
	expect(await screen.findByText('test')).toBeInTheDocument();
	expect(screen.getByText('backup')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Deploy now' })).toBeNull();
	onDeployResult({ id: 'd9', kind: 'deployment', status: 'applied', http_status: 201, body: { id: 'd9', revision_id: 'r', status: 'applied', rendered_sha256: 'x', backup: 'bak-9', problems: [], started: 's' } });
	expect(await screen.findByText('Applied')).toBeInTheDocument();
	expect(screen.getByText(/bak-9/)).toBeInTheDocument();
	expect(screen.getByText('test')).toBeInTheDocument();
});

it('a 422 result shows the problem under the steps', async () => {
	await start();
	onDeployStep({ id: 'd9', kind: 'deployment', step: 'test', state: 'failed', at: '2026-12-03T10:00:01Z' });
	onDeployResult({ id: 'd9', kind: 'deployment', status: 'failed', http_status: 422, body: { title: 'deployment failed', step: 'test', deployment_status: 'failed', problems: ['line 3: bad'] } });
	expect(await screen.findByText(/Failed at step test/)).toBeInTheDocument();
	expect(screen.getByText(/line 3: bad/)).toBeInTheDocument();
	expect(screen.getByText('test')).toBeInTheDocument();
	expect(screen.queryByText('Applied')).toBeNull();
});

it('?op= of a deployment the API no longer knows shows its row, not a blank console', async () => {
	operation.set(null);
	window.history.pushState({}, '', '/operations/deploy?op=old1');
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/deployments/old1') return Response.json({ id: 'old1', status: 'failed' });
		if (u.pathname === '/v1/draft') return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h1"' } });
		if (u.pathname === '/v1/draft/diff') return Response.json({ text: '', semantic: [] });
		if (u.pathname === '/v1/draft/validate') return Response.json({ ok: true, problems: [] });
		return Response.json({});
	});
	render(Page);
	expect(await screen.findByText(/The deployment ended as failed; details are on the Deployments page/)).toBeInTheDocument();
	window.history.pushState({}, '', '/');
});

function stubReads(diff: () => Response | Promise<Response>, draft: () => Response | Promise<Response>) {
	operation.set(null);
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/draft/diff') return diff();
		if (u.pathname === '/v1/draft/validate') return Response.json({ ok: true, problems: [] });
		if (u.pathname === '/v1/draft') return draft();
		return new Response(null, { status: 500 });
	});
}
const okDraft = () => Response.json({ head: 'h', base: 'b', changes: [{}], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h1"' } });

it('a failed diff read is said and blocks Deploy', async () => {
	stubReads(() => new Response(null, { status: 500 }), okDraft);
	render(Page);
	expect(await screen.findByText(/could not be read; reload before deploying/)).toBeInTheDocument();
	expect(await screen.findByText('dhcpd -t passed')).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Deploy now' })).toBeDisabled();
});

it('a thrown draft read is said, and Testing… ends', async () => {
	stubReads(
		() => Response.json({ text: '+a', semantic: [] }),
		() => {
			throw new TypeError('network');
		}
	);
	render(Page);
	expect(await screen.findByText(/could not be read; reload before deploying/)).toBeInTheDocument();
	const btn = await screen.findByRole('button', { name: 'Deploy now' });
	expect(btn).toBeDisabled();
});
