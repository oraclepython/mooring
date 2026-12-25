import { groupSteps } from '../../../lib/batchgroups';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { tick } from 'svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import { goto } from '$app/navigation';
import { batch, clear, legacy, queue } from '../../../lib/stores/batch';
import { draft } from '../../../lib/stores/draft';
import { forgetSecrets } from '../../../lib/stores/secrets';
import Page from './+page.svelte';

type Call = { method: string; path: string; query: string; ifMatch: string | null; key: string | null; body: any };
function mock(answer: (c: Call) => Response) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, query: u.search, ifMatch: req.headers.get('If-Match'), key: req.headers.get('Idempotency-Key'), body: text ? JSON.parse(text) : null };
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
	localStorage.clear();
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

const ITEM = 'mooring-batch-attempt';
const LOST_STAGE = 'The answer was lost. Press "Stage batch" again: a batch that is already in is not applied twice.';
const MOVED = 'This batch went in earlier, but the draft has changed since. Check the draft and the change history. The steps are kept here: clear them if the change is there, or press "Stage batch" to stage them again.';
const AGAIN = 'This batch was already in; it was not applied a second time.';
const ok = (extra: object = {}) => Response.json({ changed: true, etag: '"d2"', results: dry.results, effects: [], warnings: [], pre_existing: [], ...extra }, { headers: { ETag: '"d2"' } });
/** repeated is the answer to a key already used, with the draft still at that batch (the mocked ETag). */
const repeated = () => ok({ repeated: true, etag: '"d1"' });
const lose = (): Response => {
	throw new TypeError('connection lost');
};
const refusal = (status: number) => Response.json({ status, title: `refused ${status}` }, { status, headers: { 'Content-Type': 'application/problem+json' } });
/** scripted answers the batch POSTs in order and returns those requests. */
function scripted(...answers: (() => Response)[]) {
	const posts: Call[] = [];
	mock((c) => {
		posts.push(c);
		return answers[posts.length - 1]();
	});
	return posts;
}
async function press(posts: Call[], name = 'Stage batch') {
	const n = posts.length;
	await waitFor(() => expect(screen.getByRole('button', { name })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name }));
	await waitFor(() => expect(posts).toHaveLength(n + 1));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Clear' })).toBeInTheDocument());
	await waitFor(() => {
		if (get(batch).length) expect(screen.getByRole('button', { name })).toBeEnabled();
	});
	return posts[n];
}

it('a lost answer, then Stage again, sends the same key and says the batch was already in', async () => {
	const posts = scripted(lose, repeated);
	render(Page);
	const first = await press(posts);
	expect(await screen.findByText(LOST_STAGE)).toBeInTheDocument();
	expect(first.key).toMatch(/^[0-9a-f]{32}$/);
	expect(get(batch)).toHaveLength(2);
	const second = await press(posts);
	expect(second.key).toBe(first.key);
	expect(await screen.findByText(AGAIN)).toBeInTheDocument();
	expect(screen.getByRole('heading', { name: 'Staged' })).toBeInTheDocument();
	expect(screen.getByText('host b added')).toBeInTheDocument();
	expect(get(batch)).toEqual([]);
	expect(localStorage.getItem(ITEM)).toBeNull();
});

it('the key survives a reload', async () => {
	const posts = scripted(lose, repeated);
	const page = render(Page);
	const first = await press(posts);
	expect(JSON.parse(localStorage.getItem(ITEM)!).key).toBe(first.key);
	page.unmount();
	render(Page);
	expect((await press(posts)).key).toBe(first.key);
	expect(await screen.findByText(AGAIN)).toBeInTheDocument();
});

it('a first Stage does not say the batch was already in', async () => {
	const posts = scripted(() => ok());
	render(Page);
	await press(posts);
	expect(await screen.findByRole('heading', { name: 'Staged' })).toBeInTheDocument();
	expect(screen.queryByText(AGAIN)).toBeNull();
});

it('502 keeps the key; 422, 412 and 200 end it', async () => {
	const posts = scripted(() => refusal(502), () => refusal(422), () => refusal(412), () => ok(), () => ok());
	render(Page);
	const a = await press(posts);
	const b = await press(posts);
	expect(b.key).toBe(a.key);
	const c = await press(posts);
	expect(c.key).not.toBe(b.key);
	const d = await press(posts);
	expect(d.key).not.toBe(c.key);
	await waitFor(() => expect(get(batch)).toEqual([]));
	for (const o of ops) queue({ ...o });
	const e = await press(posts);
	expect(e.key).not.toBe(d.key);
	expect(e.key).toBeTruthy();
});

it('a changed queue gets another key: moved, added, removed', async () => {
	const posts = scripted(lose, lose, lose, lose);
	render(Page);
	const keys = [(await press(posts)).key];
	await fireEvent.click(screen.getByRole('button', { name: 'Move step 2 up' }));
	keys.push((await press(posts)).key);
	queue({ method: 'POST', path: '/v1/reservations', body: { name: 'c' } });
	keys.push((await press(posts)).key);
	await fireEvent.click(screen.getByRole('button', { name: 'Remove step 1' }));
	keys.push((await press(posts)).key);
	expect(new Set(keys).size).toBe(4);
});

it('Test sends no key and leaves a kept attempt alone; its lost answer says to test again', async () => {
	const posts = scripted(lose, () => Response.json(dry), () => refusal(422), lose);
	render(Page);
	await press(posts);
	const kept = localStorage.getItem(ITEM);
	expect(kept).not.toBeNull();
	for (let i = 0; i < 2; i++) {
		expect((await press(posts, 'Test batch')).key).toBeNull();
		expect(localStorage.getItem(ITEM)).toBe(kept);
	}
	await press(posts, 'Test batch');
	expect(await screen.findByText('The answer was lost; test the batch again')).toBeInTheDocument();
	expect(localStorage.getItem(ITEM)).toBe(kept);
});

it('two quick clicks on Stage send one request', async () => {
	const posts = scripted(() => ok(), () => ok());
	render(Page);
	const button = screen.getByRole('button', { name: 'Stage batch' });
	await Promise.all([fireEvent.click(button), fireEvent.click(button)]);
	await screen.findByRole('heading', { name: 'Staged' });
	expect(posts).toHaveLength(1);
});

it('a lost answer leaves no key secret in storage or on the page', async () => {
	const SECRET = 'ZXhhbXBsZS1vbmx5';
	clear();
	queue({ method: 'POST', path: '/v1/keys', body: { id: 'k1', name: 'k', secret: SECRET } });
	const posts = scripted(lose);
	render(Page);
	expect((await press(posts)).body.operations[0].body.secret).toBe(SECRET);
	await screen.findByText(LOST_STAGE);
	const stored = Array.from({ length: localStorage.length }, (_, i) => localStorage.getItem(localStorage.key(i)!)).join('\n');
	expect(stored).not.toContain(SECRET);
	expect(document.body.innerHTML).not.toContain(SECRET);
});

it('with localStorage throwing, a retry in this tab has the same key', async () => {
	const blocked = () => {
		throw new Error('blocked');
	};
	vi.stubGlobal('localStorage', { getItem: blocked, setItem: blocked, removeItem: blocked });
	const posts = scripted(lose, repeated, () => ok());
	render(Page);
	const first = await press(posts);
	expect(first.key).toBeTruthy();
	expect((await press(posts)).key).toBe(first.key);
	expect(await screen.findByText(AGAIN)).toBeInTheDocument();
	await waitFor(() => expect(get(batch)).toEqual([]));
	for (const o of ops) queue({ ...o });
	expect((await press(posts)).key).not.toBe(first.key);
});

it('a repeated answer for a draft that has moved on keeps the steps and ends the attempt', async () => {
	const posts = scripted(lose, () => ok({ repeated: true, etag: '"d0"' }), lose);
	draft.set({ changes: 0, warnings: 0 });
	render(Page);
	const first = await press(posts);
	const queued = get(batch);
	draft.set({ changes: 0, warnings: 0 });
	await press(posts);
	expect(await screen.findByText(MOVED)).toBeInTheDocument();
	expect(get(batch)).toEqual(queued);
	expect(screen.queryByRole('heading', { name: 'Staged' })).toBeNull();
	expect(screen.queryByText(AGAIN)).toBeNull();
	expect(screen.queryByText('host b added')).toBeNull();
	expect(localStorage.getItem(ITEM)).toBeNull();
	await waitFor(() => expect(get(draft).changes).toBe(2));
	const third = await press(posts);
	expect(third.key).toBeTruthy();
	expect(third.key).not.toBe(first.key);
});

// Stage and deploy: one operation.
const DEPLOY = 'Stage and deploy';
const CHANGED = 'The draft has changes: deploy or reset it first.';
const LOST_DEPLOY = 'The answer was lost. Press "Stage and deploy" again: a change set that is already in is not started twice.';
const accepted = (status = 202, extra: object = {}) => Response.json({ id: 'op-1', kind: 'change-set', status: 'running', stage: 'staged', ...extra }, { status });
const clean = () => {
	draft.set({ changes: 0, warnings: 0 });
	vi.mocked(goto).mockClear();
};
/** deploy presses the button and confirms; returns the request sent. */
async function deploy(posts: Call[]) {
	const n = posts.length;
	await waitFor(() => expect(screen.getByRole('button', { name: DEPLOY })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: DEPLOY }));
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: DEPLOY }));
	await waitFor(() => expect(posts).toHaveLength(n + 1));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Test batch' })).toBeEnabled()).catch(() => expect(get(batch)).toEqual([]));
	return posts[n];
}

it('Stage and deploy is off without steps', () => {
	clean();
	clear();
	render(Page);
	expect(screen.getByRole('button', { name: DEPLOY })).toBeDisabled();
	expect(screen.queryByText(CHANGED)).toBeNull();
});

it('Stage and deploy is off while the draft has changes, and says why with a link', () => {
	draft.set({ changes: 1, warnings: 0 });
	render(Page);
	expect(screen.getByRole('button', { name: DEPLOY })).toBeDisabled();
	expect(screen.getByText(CHANGED)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Draft' })).toHaveAttribute('href', '/operations/draft/diff');
});

it('Stage and deploy is off while a request runs', async () => {
	clean();
	vi.stubGlobal('fetch', () => new Promise(() => {}));
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: 'Test batch' }));
	expect(screen.getByRole('button', { name: DEPLOY })).toBeDisabled();
});

it('Stage and deploy asks first; Cancel sends nothing', async () => {
	clean();
	const posts = scripted();
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: DEPLOY }));
	expect(screen.getByRole('dialog', { name: 'Stage these 2 steps and deploy them now? dhcpd restarts.' })).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(screen.queryByRole('dialog')).toBeNull();
	expect(posts).toHaveLength(0);
});

it('a confirmed Stage and deploy sends the batch to change-sets, empties the queue and opens the operation', async () => {
	clean();
	const posts = scripted(() => accepted());
	render(Page);
	const c = await deploy(posts);
	expect(c.path).toBe('/v1/change-sets');
	expect(c.query).toBe('');
	expect(c.ifMatch).toBe('"d1"');
	expect(c.key).toMatch(/^[0-9a-f]{32}$/);
	expect(c.body).toEqual({ operations: ops });
	await waitFor(() => expect(goto).toHaveBeenCalledWith('/operations/activity/op-1'));
	expect(get(batch)).toEqual([]);
});

it('a repeated answer (200) to Stage and deploy opens the operation too', async () => {
	clean();
	const posts = scripted(() => accepted(200, { repeated: true }));
	render(Page);
	await deploy(posts);
	await waitFor(() => expect(goto).toHaveBeenCalledWith('/operations/activity/op-1'));
	expect(get(batch)).toEqual([]);
});

it('the key belongs to the kind: after a lost change-set answer Stage uses another one, and each kind keeps its own', async () => {
	clean();
	const posts = scripted(lose, lose, lose, lose);
	render(Page);
	const a = await deploy(posts);
	expect(await screen.findByText(LOST_DEPLOY)).toBeInTheDocument();
	expect(get(batch)).toHaveLength(2);
	const b = await press(posts);
	expect(b.key).not.toBe(a.key);
	expect((await deploy(posts)).key).toBe(a.key);
	expect((await press(posts)).key).toBe(b.key);
});

it.each([
	[409, 'draft_not_empty'],
	[409, 'no_change'],
	[503, 'helper_unavailable'],
	[409, 'deployment_running'],
	[422, 'invalid_value']
])('a refused Stage and deploy (%i %s) is shown, keeps the queue and goes nowhere', async (status, code) => {
	clean();
	const posts = scripted(() => Response.json({ status, title: `refused ${code}`, errors: [{ code, message: `why ${code}` }] }, { status, headers: { 'Content-Type': 'application/problem+json' } }));
	render(Page);
	await deploy(posts);
	expect(await screen.findByText(`why ${code}`)).toBeInTheDocument();
	expect(get(batch)).toHaveLength(2);
	expect(goto).not.toHaveBeenCalled();
});

it('a refused Stage and deploy marks its step; 412 asks to reload', async () => {
	clean();
	const posts = scripted(
		() => Response.json({ status: 422, title: 'refused', errors: [{ path: 'operations[1].body.mac', code: 'bad', message: 'bad mac' }] }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } }),
		() => refusal(412)
	);
	render(Page);
	await deploy(posts);
	expect(await screen.findByText('The batch was refused; see the marked steps.')).toBeInTheDocument();
	expect(screen.getByText(/bad mac/)).toBeInTheDocument();
	await deploy(posts);
	expect(await screen.findByText(/The draft changed elsewhere/)).toBeInTheDocument();
	expect(get(batch)).toHaveLength(2);
});

it('a lost key secret blocks Stage and deploy', async () => {
	clean();
	const posts = scripted();
	clear();
	queue({ method: 'POST', path: '/v1/keys', body: { id: 'k1', name: 'k', secret: 'ZXhhbXBsZQ==' } });
	forgetSecrets();
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: DEPLOY }));
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: DEPLOY }));
	expect(await screen.findByText(/holds a key secret that was not kept/)).toBeInTheDocument();
	expect(posts).toHaveLength(0);
});

it('one step is asked about as one step', async () => {
	clean();
	clear();
	queue({ ...ops[0] });
	scripted();
	render(Page);
	await fireEvent.click(screen.getByRole('button', { name: DEPLOY }));
	expect(screen.getByRole('dialog', { name: 'Stage this step and deploy it now? dhcpd restarts.' })).toBeInTheDocument();
});

const ASK_AGAIN = 'The answer to this change set was lost. Ask again? If it never arrived, it is staged and deployed now, and dhcpd restarts.';
const changed = async () => {
	draft.set({ changes: 2, warnings: 0 });
	await tick();
};

it.each([false, true])('a lost change-set answer can be asked for again while the draft has changes (reload: %s)', async (reload) => {
	clean();
	const posts = scripted(lose, () => accepted(200, { repeated: true }));
	let page = render(Page);
	const first = await deploy(posts);
	await screen.findByText(LOST_DEPLOY);
	await changed();
	if (reload) {
		page.unmount();
		page = render(Page);
	}
	await waitFor(() => expect(screen.getByRole('button', { name: DEPLOY })).toBeEnabled());
	expect(screen.queryByText(CHANGED)).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: DEPLOY }));
	const dialog = screen.getByRole('dialog', { name: ASK_AGAIN });
	await fireEvent.click(within(dialog).getByRole('button', { name: DEPLOY }));
	await waitFor(() => expect(goto).toHaveBeenCalledWith('/operations/activity/op-1'));
	expect(posts[1].key).toBe(first.key);
	expect(get(batch)).toEqual([]);
});

it('a lost answer opens the button for exactly the queue it was made for, and not for Stage', async () => {
	clean();
	const posts = scripted(lose);
	render(Page);
	await deploy(posts);
	await screen.findByText(LOST_DEPLOY);
	await changed();
	await waitFor(() => expect(screen.getByRole('button', { name: DEPLOY })).toBeEnabled());
	queue({ method: 'POST', path: '/v1/reservations', body: { name: 'c' } });
	await waitFor(() => expect(screen.getByRole('button', { name: DEPLOY })).toBeDisabled());
	expect(screen.getByText(CHANGED)).toBeInTheDocument();
});

it('asking again with an unused key: the refusal is shown and the attempt ends', async () => {
	clean();
	const posts = scripted(lose, () => Response.json({ status: 409, title: 'refused', errors: [{ code: 'draft_not_empty', message: 'the draft has pending changes' }] }, { status: 409, headers: { 'Content-Type': 'application/problem+json' } }));
	render(Page);
	await deploy(posts);
	await screen.findByText(LOST_DEPLOY);
	await changed();
	await deploy(posts);
	expect(await screen.findByText('the draft has pending changes')).toBeInTheDocument();
	await waitFor(() => expect(screen.getByRole('button', { name: DEPLOY })).toBeDisabled());
	expect(screen.getByText(CHANGED)).toBeInTheDocument();
});
