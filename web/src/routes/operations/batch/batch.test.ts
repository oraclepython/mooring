import { groupSteps } from '../../../lib/batchgroups';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import { batch, clear, legacy, queue } from '../../../lib/stores/batch';
import { draft } from '../../../lib/stores/draft';
import { forgetSecrets } from '../../../lib/stores/secrets';
import Page from './+page.svelte';

type Call = { method: string; path: string; query: string; ifMatch: string | null; body: any };
function mock(answer: (c: Call) => Response) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, query: u.search, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft')
			return Response.json({ head: 'h', base: 'b', changes: [{}, {}], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"d1"' } });
		return answer(c);
	});
	return calls;
}
const ops = [
	{ method: 'POST', path: '/v1/reservations', body: { name: 'a' } },
	{ method: 'POST', path: '/v1/reservations', body: { name: 'b', mac: 'zz' } }
] as const;
beforeEach(() => {
	clear();
	for (const o of ops) queue({ ...o });
});
afterEach(() => vi.unstubAllGlobals());

const dry = {
	dry_run: true,
	etag: '"d1"',
	changed: true,
	results: [
		{ index: 0, status: 201, summary: 'host a added' },
		{ index: 1, status: 201, summary: 'host b added' }
	],
	effects: [{ subject: 'host a', key: 'ip', new: '10.0.0.5' }],
	warnings: [{ check: 'W1', subject: 'host a', severity: 'warning', message: 'no reverse zone' }],
	diff: { text: '+host a {', semantic: [] },
	test: { ran: true, ok: true, problems: [] }
};

it('lists steps with method and path, and reorders and removes', async () => {
	mock(() => new Response(null, { status: 500 }));
	render(Page);
	expect(screen.getAllByText('/v1/reservations')).toHaveLength(2);
	await fireEvent.click(screen.getByRole('button', { name: 'Move step 2 up' }));
	expect(get(batch)[0].body).toEqual({ name: 'b', mac: 'zz' });
	await fireEvent.click(screen.getByRole('button', { name: 'Remove step 1' }));
	expect(get(batch)).toHaveLength(1);
});

it('Test sends the dry-run query, the ops in order and the draft ETag; shows the answer', async () => {
	const calls = mock(() => Response.json(dry, { headers: { ETag: '"d1"' } }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Test batch' }));
	expect(await screen.findByText('dhcpd -t passed')).toBeInTheDocument();
	const post = calls.find((c) => c.method === 'POST')!;
	expect(post.path).toBe('/v1/draft/batch');
	expect(post.query).toBe('?dry_run=true');
	expect(post.ifMatch).toBe('"d1"');
	expect(post.body.operations).toEqual(ops);
	expect(screen.getByText('host a added')).toBeInTheDocument();
	expect(screen.getByText(/no reverse zone/)).toBeInTheDocument();
	expect(screen.getByText('+host a {')).toBeInTheDocument();
	expect(get(batch)).toHaveLength(2);
});

it('a test that did not run shows the reason', async () => {
	mock(() => Response.json({ ...dry, test: { ran: false, reason: 'no_helper' } }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Test batch' }));
	expect(await screen.findByText(/not run/)).toBeInTheDocument();
	expect(screen.getByText(/no_helper/)).toBeInTheDocument();
});

it('a refused Stage marks only step 1 and keeps the queue', async () => {
	mock(() =>
		Response.json(
			{ status: 422, title: 'batch refused', errors: [{ path: 'operations[1].body.mac', code: 'invalid_mac', message: 'not a MAC address' }] },
			{ status: 422, headers: { 'Content-Type': 'application/problem+json' } }
		)
	);
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Stage batch' }));
	const msg = await screen.findByText(/not a MAC address/);
	expect(screen.getAllByText(/not a MAC address/)).toHaveLength(1);
	expect(msg.closest('tr')).toBe(screen.getAllByRole('row').filter((r) => r.querySelector('td'))[1]);
	expect(get(batch)).toHaveLength(2);
});

it('412 shows a message and Reload and keeps the queue', async () => {
	mock(() => Response.json({ status: 412, title: 'precondition failed' }, { status: 412 }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Stage batch' }));
	expect(await screen.findByText(/draft changed elsewhere/)).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument();
	expect(get(batch)).toHaveLength(2);
});

it('a successful Stage clears the queue, refreshes the draft bar and shows the summaries', async () => {
	let staged = false;
	const calls = mock((c) => {
		staged = true;
		return Response.json({ changed: true, etag: '"d2"', results: dry.results, effects: dry.effects, warnings: dry.warnings, pre_existing: [] }, { headers: { ETag: '"d2"' } });
	});
	draft.set({ changes: 0, warnings: 0 });
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Stage batch' }));
	expect(await screen.findByText('host b added')).toBeInTheDocument();
	expect(staged).toBe(true);
	expect(screen.getByText(/no reverse zone/)).toBeInTheDocument();
	expect(screen.getByText(/10\.0\.0\.5/)).toBeInTheDocument();
	expect(get(batch)).toEqual([]);
	await waitFor(() => expect(get(draft).changes).toBe(2));
	const post = calls.find((c) => c.method === 'POST')!;
	expect(post.query).toBe('');
});

it('Clear asks first', async () => {
	mock(() => new Response(null, { status: 500 }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
	expect(get(batch)).toHaveLength(2);
	await fireEvent.click(screen.getByRole('button', { name: 'Clear batch' }));
	expect(get(batch)).toEqual([]);
});

it('a corrupt stored queue does not crash the page', async () => {
	mock(() => new Response(null, { status: 500 }));
	window.dispatchEvent(new StorageEvent('storage', { key: 'mooring-batch-v2', newValue: JSON.stringify([null, 1, {}, { method: 'GET', path: '/v1/x' }, { method: 'POST', path: '/v1/ok', body: {} }]) }));
	render(Page);
	expect(screen.getAllByText('/v1/ok')).toHaveLength(1);
});

it('moving a step after Test clears results and the test panel', async () => {
	mock(() => Response.json(dry, { headers: { ETag: '"d1"' } }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Test batch' }));
	expect(await screen.findByText('dhcpd -t passed')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Move step 2 up' }));
	expect(screen.queryByText('host a added')).toBeNull();
	expect(screen.queryByText('dhcpd -t passed')).toBeNull();
});

it('Stage removes only the ops that were sent, keeping one added in flight', async () => {
	let release: () => void = () => {};
	const gate = new Promise<void>((r) => (release = r));
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (req.method === 'GET') return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"d1"' } });
		expect(u.pathname).toBe('/v1/draft/batch');
		await gate;
		return Response.json({ changed: true, etag: '"d2"', results: dry.results, effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"d2"' } });
	});
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Stage batch' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Stage batch' })).toBeDisabled());
	queue({ method: 'POST', path: '/v1/reservations', body: { name: 'late' } });
	release();
	await screen.findByText('host b added');
	await waitFor(() => expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/reservations', body: { name: 'late' } }]));
});

it('Test sends only method, path and body, never form', async () => {
	clear();
	queue({ method: 'POST', path: '/v1/reservations', body: { name: 'a' }, form: '/reservations/new' });
	const calls = mock(() => Response.json(dry, { headers: { ETag: '"d1"' } }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Test batch' }));
	await screen.findByText('dhcpd -t passed');
	const post = calls.find((c) => c.method === 'POST')!;
	expect(post.body.operations).toEqual([{ method: 'POST', path: '/v1/reservations', body: { name: 'a' } }]);
	expect(JSON.stringify(post.body)).not.toContain('form');
});

it('Edit is shown only for steps with a form, linking to it with step=<i>', async () => {
	clear();
	queue({ method: 'POST', path: '/v1/a', body: {} });
	queue({ method: 'POST', path: '/v1/reservations', body: { name: 'a' }, form: '/reservations/new' });
	queue({ method: 'PUT', path: '/v1/global/options/routers', body: { value: '1' }, form: '/global?edit=option:routers' });
	mock(() => new Response(null, { status: 500 }));
	render(Page);
	const edits = screen.getAllByRole('link', { name: /^Edit step/ });
	expect(edits).toHaveLength(2);
	expect(screen.getByRole('link', { name: 'Edit step 2' })).toHaveAttribute('href', '/reservations/new?step=1');
	expect(screen.getByRole('link', { name: 'Edit step 3' })).toHaveAttribute('href', '/global?edit=option:routers&step=2');
	expect(screen.queryByRole('link', { name: 'Edit step 1' })).not.toBeInTheDocument();
});

it('steps of an earlier version are listed for re-entry until dismissed', async () => {
	clear();
	legacy.set([{ method: 'PATCH', path: '/v1/reservations/dcasus', body: { mac: 'aa:bb:cc:00:00:01' } }]);
	mock(() => new Response(null, { status: 500 }));
	render(Page);
	const box = screen.getByText(/Steps queued by an earlier version of Mooring cannot be used; re-enter them:/).closest('[role="status"]')!;
	expect(box).toHaveTextContent('PATCH /v1/reservations/dcasus');
	expect(box).toHaveTextContent('"mac": "aa:bb:cc:00:00:01"');
	await fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
	expect(screen.queryByText(/earlier version of Mooring/)).not.toBeInTheDocument();
	expect(get(legacy)).toEqual([]);
});

it('groups the steps by entity, named by the create body, with global steps apart', async () => {
	mock(() => new Response(null, { status: 500 }));
	clear();
	const h = 'host=01a2435d-53ed-7831-89f0-f4f9cf8e7975';
	queue({ method: 'POST', path: '/v1/reservations', body: { id: h, name: 'printer', mac: '02:00:00:00:00:01' } });
	queue({ method: 'PATCH', path: '/v1/global', body: { options: [] } });
	queue({ method: 'PUT', path: `/v1/reservations/${h}/options/routers`, body: { value: '10.0.0.1' } });
	render(Page);
	const heads = screen.getAllByRole('columnheader').filter((e) => e.getAttribute('colspan') === '5');
	expect(heads.map((e) => e.textContent?.trim())).toEqual(['host printer', 'Global and comments']);
	expect(screen.getAllByRole('row').filter((r) => r.querySelector('td'))).toHaveLength(3);
});

it('Test and Apply send the held secret; a lost secret blocks them with the step number', async () => {
	clear();
	queue({ method: 'POST', path: '/v1/keys', body: { name: 'k', algorithm: 'hmac-sha256', secret: 'ZXhhbXBsZS1vbmx5' } });
	const calls = mock(() => Response.json(dry, { headers: { ETag: '"d1"' } }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: /test/i }));
	await waitFor(() => expect(calls.some((c) => c.path === '/v1/draft/batch')).toBe(true));
	const c = calls.find((x) => x.path === '/v1/draft/batch')!;
	expect(c.body.operations[0].body.secret).toBe('ZXhhbXBsZS1vbmx5');
	expect(JSON.stringify(c.body)).not.toContain('secretRef');
	forgetSecrets();
	calls.length = 0;
	await fireEvent.click(screen.getByRole('button', { name: /test/i }));
	await screen.findByText(/Step 1 of the batch holds a key secret/);
	expect(calls.some((x) => x.path === '/v1/draft/batch')).toBe(false);
});

it('marks a held secret and a lost one, and the secret appears nowhere on the page', async () => {
	mock(() => new Response(null, { status: 500 }));
	clear();
	const SECRET = 'ZXhhbXBsZS1vbmx5';
	queue({ method: 'POST', path: '/v1/keys', body: { id: 'k1', name: 'k', secret: SECRET }, form: '/config/keys/new' });
	queue({ method: 'POST', path: '/v1/keys', body: { id: 'k2', name: 'j' }, form: '/config/keys/new', secretRef: 'b'.repeat(32) });
	render(Page);
	expect(screen.getByText('with a secret, kept in this tab only')).toBeVisible();
	expect(screen.getByRole('alert')).toHaveTextContent('secret not kept: edit this step and type it again');
	expect(screen.getByText(/key secrets only in this tab's memory/)).toBeVisible();
	expect(document.body.innerHTML).not.toContain(SECRET);
	forgetSecrets();
	await waitFor(() => expect(screen.getAllByRole('alert')).toHaveLength(2));
});

const refused = (findings: unknown[], errors: unknown[] = []) =>
	Response.json({ status: 422, title: 'batch refused', errors, findings }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } });
const dataRows = () => screen.getAllByRole('row').filter((r) => r.querySelector('td'));

it('a finding with a step shows in its row', async () => {
	mock(() => refused([{ check: 'S-dup-mac', subject: 'host b', severity: 'error', message: 'MAC is already used', step: 1 }]));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Stage batch' }));
	const msg = await screen.findByText(/MAC is already used/);
	expect(screen.getAllByText(/MAC is already used/)).toHaveLength(1);
	expect(msg.closest('tr')).toBe(dataRows()[1]);
	expect(dataRows()[1]).toHaveClass('bad');
	expect(dataRows()[0]).not.toHaveClass('bad');
	expect(screen.getByText('The batch was refused; see the marked steps.')).toBeInTheDocument();
});

it('a finding without a step stays on top', async () => {
	mock(() => refused([{ check: 'S-dup-mac', subject: 'host b', severity: 'error', message: 'MAC is already used' }]));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Stage batch' }));
	const msg = await screen.findByText(/MAC is already used/);
	expect(msg.closest('tr')).toBeNull();
	expect(screen.queryByText('The batch was refused; see the marked steps.')).not.toBeInTheDocument();
});

it('both: the row and the top', async () => {
	mock(() =>
		refused([
			{ check: 'S-dup-mac', subject: 'host b', severity: 'error', message: 'MAC is already used', step: 1 },
			{ check: 'S-other', subject: 'host a', severity: 'error', message: 'no step here' }
		])
	);
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Stage batch' }));
	expect((await screen.findByText(/MAC is already used/)).closest('tr')).toBe(dataRows()[1]);
	expect(screen.getByText(/no step here/).closest('tr')).toBeNull();
	expect(screen.queryByText('The batch was refused; see the marked steps.')).not.toBeInTheDocument();
});

it('the first step is number 1', async () => {
	mock(() => new Response(null, { status: 500 }));
	render(Page);
	const first = dataRows().map((r) => r.querySelector('td')!.textContent?.trim());
	expect(first).toEqual(['1', '2']);
});

it('a dry-run warning names its step', async () => {
	mock(() => Response.json({ ...dry, warnings: [{ check: 'W1', subject: 'host b', severity: 'warning', message: 'no reverse zone', step: 1 }] }, { headers: { ETag: '"d1"' } }));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Test batch' }));
	const msg = await screen.findAllByText(/no reverse zone/);
	expect(msg).toHaveLength(2);
	expect(msg.some((m) => m.closest('tr') === dataRows()[1])).toBe(true);
	expect(msg.some((m) => m.closest('li')?.textContent?.startsWith('step 2: '))).toBe(true);
});

it('a block step is grouped under its block and links to its page', () => {
	const b = 'if=01a2435d-53ed-7831-89f0-f4f9cf8e7976';
	const c = 'on=01a2435d-53ed-7831-89f0-f4f9cf8e7977';
	const form = `/config/groups/x/blocks?edit=block:${b}`;
	const groups = groupSteps([
		{ method: 'DELETE', path: `/v1/blocks/${b}` },
		{ method: 'PATCH', path: `/v1/blocks/${b}`, body: {}, form },
		{ method: 'POST', path: `/v1/blocks/${c}/blocks`, body: {} },
		{ method: 'POST', path: '/v1/global/blocks', body: {} }
	]);
	expect(groups.map((g) => [g.title, g.steps, g.created, g.href])).toEqual([
		[`if block ${b}`, [0, 1], false, '/config/groups/x/blocks'],
		[`on block ${c}`, [2], false, null],
		['Global and comments', [3], false, null]
	]);
});
