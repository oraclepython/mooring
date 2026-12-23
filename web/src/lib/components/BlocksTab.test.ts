import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', () => ({ page: { params: {}, url: new URL('http://x/') } }));
import { problemOf } from '../api/client';
import { entityCall } from '../api/entity';
import { batch, clear, queue, type BatchOp } from '../stores/batch';
import { checked } from '../testing';
import BlocksTab from './BlocksTab.svelte';
import type { BlockWrite } from './BlocksTab.svelte';

const A = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
const N = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8402';

let list: Record<string, unknown>[];
let nested: Record<string, unknown>;
let version: number;
let nestedEtag: string | null;
let listReads: number;
let writes: { method: string; path: string; ifMatch: string | null; body: unknown }[];
let writeReply: () => Response | Promise<Response>;
let listReply: (() => Response) | null;
let kinds: string[];
let idReply: (kind: string) => Response | Promise<Response>;
let checkStatus: number;
let checks: { ifMatch: string | null; step: number; operations: BatchOp[] }[];
let warnings: { check: string; message: string }[];
let blockReply: (() => Response) | null;

const UI = '/config/global/blocks';
const UUID = '01a2421f-1f6d-7173-ac8f-e711a9bf85';

beforeEach(() => {
	list = [{ id: A, kind: 'if', expr_text: 'known', body: [{ text: 'a;' }], elsifs: [{ expr_text: 'static', body: [] }] }];
	nested = { id: N, kind: 'if', expr_text: 'inner', body: [{ text: 'old-inner;' }] };
	version = 1;
	nestedEtag = null;
	listReads = 0;
	writes = [];
	writeReply = () => Response.json({ effects: [], warnings: [] });
	listReply = null;
	kinds = [];
	idReply = (kind) => Response.json({ id: `${kind}=${UUID}0${kinds.length}` });
	checks = [];
	checkStatus = 0;
	warnings = [];
	blockReply = null;
	clear();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		const etag = `"e${version}"`;
		if (req.method === 'GET' && path === '/v1/global/blocks') {
			listReads++;
			return listReply ? listReply() : Response.json({ blocks: list }, { headers: { ETag: etag } });
		}
		if (req.method === 'GET' && path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === '/v1/ids') {
			const { kind } = await req.json();
			kinds.push(kind);
			return idReply(kind);
		}
		if (path === '/v1/draft/batch/check') {
			const sent = await req.json();
			checks.push({ ifMatch: req.headers.get('If-Match'), ...sent });
			if (checkStatus) return Response.json({ status: checkStatus, title: 'the draft changed' }, { status: checkStatus });
			return Response.json({ step: sent.step, warnings });
		}
		if (req.method === 'GET' && path === `/v1/blocks/${A}`) return blockReply ? blockReply() : Response.json(list[0], { headers: { ETag: etag } });
		if (req.method === 'GET' && path === `/v1/blocks/${N}`) return Response.json(nested, { headers: { ETag: nestedEtag ?? etag } });
		const text = await req.text();
		writes.push({ method: req.method, path, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : undefined });
		if (req.headers.get('If-Match') !== etag) return Response.json({ status: 412, title: 'the draft changed' }, { status: 412 });
		const r = await writeReply();
		if (r.ok) version++;
		return r;
	});
});
afterEach(() => vi.unstubAllGlobals());

const write: BlockWrite = async (method, path, etag, body) => {
	const r = await entityCall(method, path, { etag, body });
	return r.data ? null : problemOf(r.response, r.error);
};
const show = (extra: Record<string, unknown> = {}) => render(BlocksTab, { base: '/v1/global', ui: UI, step: null, write, ...extra });
const flush = () => new Promise((r) => setTimeout(r, 30));
const button = (name: string | RegExp) => screen.getByRole('button', { name });
const click = async (name: string | RegExp) => fireEvent.click(await screen.findByRole('button', { name }));
const type = (label: string, value: string) => fireEvent.input(screen.getByLabelText(label), { target: { value } });
const apply = () => click('Apply to draft');
const withNested = () => (list = [{ id: A, kind: 'if', expr_text: 'known', body: [{ block: N, kind: 'if' }] }]);

it('a new block is sent with the ETag of the read', async () => {
	show();
	await click('+ block');
	await type('Condition', 'exists x');
	await apply();
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0]).toMatchObject({ method: 'POST', path: '/v1/global/blocks', ifMatch: '"e1"', body: { kind: 'if', expr: { text: 'exists x' } } });
	await waitFor(() => expect(listReads).toBe(2));
	expect(screen.queryByLabelText('Condition')).toBeNull();
});

it('an edit sends the changed fields to the block', async () => {
	show();
	await click('Edit if block known');
	await type('Condition', 'unknown');
	await apply();
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0]).toEqual({ method: 'PATCH', path: `/v1/blocks/${A}`, ifMatch: '"e1"', body: { expr: { text: 'unknown' } } });
});

it('a nested block is created in the branch chosen', async () => {
	show();
	await click('Add a block inside if block known');
	await fireEvent.change(screen.getByLabelText('Branch'), { target: { value: 'elsif/0' } });
	await type('Condition', 'x');
	await apply();
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0]).toMatchObject({ method: 'POST', path: `/v1/blocks/${A}/blocks`, ifMatch: '"e1"', body: { kind: 'if', branch: 'elsif/0' } });
});

it('a switch without cases offers no nested block', async () => {
	list = [{ id: A, kind: 'switch', expr_text: 'x', cases: [] }];
	show();
	expect(await screen.findByRole('button', { name: 'Edit switch block x' })).toBeVisible();
	expect(screen.queryByRole('button', { name: 'Add a block inside switch block x' })).toBeNull();
});

it('an edit after the draft changed elsewhere is refused, not sent with a fresh ETag', async () => {
	show();
	await click('Edit if block known');
	await type('Condition', 'unknown');
	version = 7;
	await apply();
	expect(await screen.findByRole('button', { name: 'Reload (drops what you typed)' })).toBeVisible();
	await flush();
	expect(writes.map((w) => w.ifMatch)).toEqual(['"e1"']);
	await click('Reload (drops what you typed)');
	await waitFor(() => expect(listReads).toBe(2));
	expect(screen.queryByLabelText('Condition')).toBeNull();
});

it('after a write the nested blocks are read again', async () => {
	withNested();
	show();
	expect(await screen.findByText('old-inner;')).toBeVisible();
	nested = { ...nested, body: [{ text: 'new-inner;' }] };
	// A write elsewhere: the card holding the nested block is not replaced by a form.
	await click('+ block');
	await type('Condition', 'exists x');
	await apply();
	expect(await screen.findByText('new-inner;')).toBeVisible();
});

it('a nested block read at another ETag makes the list read again, once', async () => {
	withNested();
	nestedEtag = '"other"';
	show();
	expect(await screen.findByText('The draft is changing; reload the page')).toBeVisible();
	await flush();
	expect(listReads).toBe(2);
	nestedEtag = null;
	await click('Reload');
	await waitFor(() => expect(screen.queryByText('The draft is changing; reload the page')).toBeNull());
	expect(listReads).toBe(3);
});

it('a nested block read at another ETag does not drop an open form', async () => {
	withNested();
	let release: () => void = () => {};
	const held = new Promise<void>((r) => (release = r));
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.url.includes('/v1/blocks/')) await held;
		return inner(req);
	});
	nestedEtag = '"other"';
	show();
	// + block, not Edit: editing the card would take the nested block away.
	await click('+ block');
	await type('Condition', 'typed');
	release();
	await flush();
	expect(listReads).toBe(1);
	expect(screen.getByLabelText('Condition')).toHaveValue('typed');
});

it('while a form is open the other buttons are off', async () => {
	list.push({ id: N, kind: 'define', name: 'f', body: [] });
	show();
	await click('Edit if block known');
	for (const n of ['Edit define block f', 'Delete define block f', 'Add a block inside define block f', '+ block']) expect(button(n)).toBeDisabled();
	await click('Cancel');
	expect(button('Edit define block f')).toBeEnabled();
});

it('a refused delete says who calls the define', async () => {
	list = [{ id: A, kind: 'define', name: 'f', body: [] }];
	writeReply = () => Response.json({ status: 409, title: 'define f is called by if block known' }, { status: 409 });
	show();
	await click('Delete define block f');
	await click('Delete');
	expect(await screen.findByText('define f is called by if block known')).toBeVisible();
});

it('a refused edit keeps what was typed', async () => {
	writeReply = () => Response.json({ status: 422, title: 'invalid', errors: [{ path: 'expr', code: 'x', message: 'bad condition' }] }, { status: 422 });
	show();
	await click('Edit if block known');
	await type('Condition', 'nonsense');
	await apply();
	expect(await screen.findByText('bad condition')).toBeVisible();
	expect(screen.getByLabelText('Condition')).toHaveValue('nonsense');
	expect(listReads).toBe(1);
});

it('a refusal of a form that was cancelled meanwhile is still said', async () => {
	let release: (r: Response) => void = () => {};
	writeReply = () => new Promise<Response>((r) => (release = r));
	show();
	await click('Edit if block known');
	await type('Condition', 'x');
	await apply();
	await waitFor(() => expect(writes).toHaveLength(1));
	await click('Cancel');
	release(Response.json({ status: 409, title: 'refused late' }, { status: 409 }));
	expect(await screen.findByText('refused late')).toBeVisible();
});

it('a failed re-read drops the list', async () => {
	show();
	await click('Edit if block known');
	await type('Condition', 'unknown');
	listReply = () => Response.json({ status: 500, title: 'store closed' }, { status: 500 });
	await apply();
	expect(await screen.findByText('store closed')).toBeVisible();
	expect(screen.queryByText('a;')).toBeNull();
	expect(screen.queryByRole('button', { name: '+ block' })).toBeNull();
});

it('delete asks first', async () => {
	show();
	await click('Delete if block known');
	expect(screen.getByText('Delete this if block with everything in it?')).toBeVisible();
	expect(writes).toHaveLength(0);
	await click('Delete');
	await waitFor(() => expect(writes).toEqual([{ method: 'DELETE', path: `/v1/blocks/${A}`, ifMatch: '"e1"', body: undefined }]));
	await waitFor(() => expect(listReads).toBe(2));
});

it('a delete after the draft changed elsewhere says so and reads the list again', async () => {
	show();
	await screen.findByText('a;');
	version = 7;
	list = [{ id: A, kind: 'if', expr_text: 'known', body: [{ text: 'theirs;' }] }];
	await click('Delete if block known');
	await click('Delete');
	expect(await screen.findByText('theirs;')).toBeVisible();
	expect(screen.getByText(/nothing was deleted/)).toBeVisible();
	expect(writes.map((w) => w.ifMatch)).toEqual(['"e1"']);
});

const add = async () => {
	await waitFor(() => expect(button('Add to batch')).toBeEnabled());
	await fireEvent.click(button('Add to batch'));
	await checked();
};
/** queues op and renders the tab in step mode on it */
const showStep = (op: BatchOp) => {
	queue(op);
	return show({ step: { n: 0, op, form: op.form! } });
};
const Q = `if=${UUID}77`;
const queued: BatchOp = { method: 'POST', path: '/v1/global/blocks', body: { kind: 'if', expr: { text: 'exists q' }, body: [{ text: 'q;' }], else: { body: [] }, id: Q }, form: `${UI}?edit=block` };
const change: BatchOp = { method: 'PATCH', path: `/v1/blocks/${A}`, body: { expr: { text: 'queued' } }, form: `${UI}?edit=block:${A}` };

it('Add to batch queues the create with an id, its form and the ETag of the read', async () => {
	show();
	await click('+ block');
	await type('Condition', 'exists x');
	await add();
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/global/blocks', body: { kind: 'if', expr: { text: 'exists x' }, body: [{ text: '' }], id: `if=${UUID}01` }, form: `${UI}?edit=block` }]);
	expect(checks.map((c) => c.ifMatch)).toEqual(['"e1"']);
	expect(screen.queryByLabelText('Condition')).toBeNull();
	expect(screen.getByText('Added to the batch as step 1')).toBeVisible();
	expect(writes).toHaveLength(0);
	expect(listReads).toBe(1);
});

it('an edit is queued as a change of the block, and a delete without a form', async () => {
	show();
	await click('Edit if block known');
	expect(button('Add to batch')).toBeDisabled();
	await type('Condition', 'unknown');
	await add();
	await click('Add delete to batch: if block known');
	await checked();
	expect(get(batch)).toEqual([
		{ method: 'PATCH', path: `/v1/blocks/${A}`, body: { expr: { text: 'unknown' } }, form: `${UI}?edit=block:${A}` },
		{ method: 'DELETE', path: `/v1/blocks/${A}` }
	]);
	expect(screen.queryByText(/Added to the batch as step/)).toBeNull();
	expect(screen.getByRole('link', { name: 'Edit step 1' })).toHaveAttribute('href', `${UI}?edit=block:${A}&step=0`);
	expect(screen.getByText(/Step 1 changes if block/)).toBeVisible();
	expect(screen.queryByText(/Step 2/)).toBeNull();
	expect(kinds).toEqual([]);
});

it('a warning of the check is still shown after the form closed', async () => {
	warnings = [{ check: 'C9', message: 'careful' }];
	show();
	await click('+ block');
	await type('Condition', 'x');
	await add();
	expect(screen.queryByLabelText('Condition')).toBeNull();
	expect(screen.getByText('C9: careful')).toBeVisible();
	await click('+ block');
	expect(screen.queryByText('C9: careful')).toBeNull();
});

it('a changed kind asks for a new id', async () => {
	let release: () => void = () => {};
	const held = new Promise<void>((r) => (release = r));
	idReply = async (kind) => {
		if (kind === 'if') await held;
		return Response.json({ id: `${kind}=${UUID}0${kind === 'if' ? 1 : 2}` });
	};
	show();
	await click('+ block');
	await waitFor(() => expect(kinds).toEqual(['if']));
	await fireEvent.change(screen.getByLabelText('Block kind'), { target: { value: 'on' } });
	await waitFor(() => expect(kinds).toEqual(['if', 'on']));
	release();
	await flush();
	await add();
	expect(get(batch)[0].body).toMatchObject({ kind: 'on', id: `on=${UUID}02` });
});

it('without an id nothing can be queued', async () => {
	idReply = () => Response.json({ status: 500, title: 'no ids today' }, { status: 500 });
	show();
	await click('+ block');
	expect(await screen.findByText('no ids today')).toBeVisible();
	expect(button('Add to batch')).toBeDisabled();
	await apply();
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0].body).not.toHaveProperty('id');
});

it('a queued block can get a nested one in the same batch', async () => {
	queue(queued);
	show();
	await screen.findByText('a;');
	expect(screen.getByText(/Step 1 \(only in the batch\): new if block/)).toHaveTextContent('exists q');
	await click('Add a block inside step 1');
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).toBeNull();
	await fireEvent.change(screen.getByLabelText('Branch'), { target: { value: 'else' } });
	await type('Condition', 'inner');
	await add();
	expect(get(batch)[1]).toMatchObject({ method: 'POST', path: `/v1/blocks/${Q}/blocks`, body: { kind: 'if', branch: 'else', expr: { text: 'inner' }, id: `if=${UUID}01` }, form: `${UI}?edit=block` });
	expect(screen.getByText('Added to the batch as step 2')).toBeVisible();
});

it('step edit of a create keeps id and branch', async () => {
	showStep({ ...queued, path: `/v1/blocks/${A}/blocks`, body: { ...(queued.body as object), branch: 'else' } });
	expect(screen.getByLabelText('Condition')).toHaveValue('exists q');
	expect(screen.queryByLabelText('Block kind')).toBeNull();
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).toBeNull();
	expect(screen.getAllByRole('button', { name: 'Cancel' })).toHaveLength(1);
	await type('Condition', 'exists r');
	await click('Update step');
	await waitFor(() => expect(get(batch)[0].body).toMatchObject({ kind: 'if', branch: 'else', id: Q, expr: { text: 'exists r' }, body: [{ text: 'q;' }] }));
	expect(get(batch)).toHaveLength(1);
	expect(kinds).toEqual([]);
});

it('step edit of a change shows the queued text and sends the difference to the draft', async () => {
	showStep(change);
	expect(await screen.findByLabelText('Condition')).toHaveValue('queued');
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).toBeNull();
	await type('Condition', 'known');
	expect(button('Update step')).toBeDisabled();
	await type('Condition', 'other');
	await click('Update step');
	await waitFor(() => expect(get(batch)[0]).toEqual({ ...change, body: { expr: { text: 'other' } } }));
	expect(checks.map((c) => c.step)).toEqual([0]);
});

it('step edit of a block that is gone says so', async () => {
	blockReply = () => Response.json({ status: 404, title: 'no such block' }, { status: 404 });
	showStep(change);
	expect(await screen.findByText(/exists only in the batch; remove it/)).toBeVisible();
	expect(screen.queryByLabelText('Condition')).toBeNull();
});

it('a malformed step does not break the page', async () => {
	queue({ method: 'POST', path: '/v1/global/blocks', body: 'nonsense', form: `${UI}?edit=block` });
	queue({ method: 'POST', path: '/v1/global/blocks', body: { kind: 'if', expr: 5, elsifs: [null], id: '../x' }, form: `${UI}?edit=block` });
	show();
	await screen.findByText('a;');
	expect(screen.getByRole('link', { name: 'Edit step 1' })).toBeVisible();
	expect(screen.getByRole('link', { name: 'Edit step 2' })).toBeVisible();
	expect(screen.queryByRole('button', { name: /Add a block inside step/ })).toBeNull();
});

it('a step of an unknown kind or with a bad id cannot be edited', async () => {
	for (const op of [
		{ method: 'POST', path: '/v1/global/blocks', body: { kind: 'nope' }, form: `${UI}?edit=block` },
		{ method: 'PATCH', path: '/v1/blocks/NOT-AN-ID', body: {}, form: `${UI}?edit=block:x` }
	] as BatchOp[]) {
		const r = showStep(op);
		expect(await screen.findByText(/exists only in the batch; remove it/)).toBeVisible();
		r.unmount();
		clear();
	}
});

it('Add to batch after the draft changed elsewhere offers Reload, which reads the list again', async () => {
	show();
	await click('Edit if block known');
	await type('Condition', 'x');
	checkStatus = 412;
	await add();
	expect(get(batch)).toHaveLength(0);
	expect(screen.getByLabelText('Condition')).toHaveValue('x');
	version = 7;
	checkStatus = 0;
	await click('Reload (drops what you typed)');
	await waitFor(() => expect(listReads).toBe(2));
	await waitFor(() => expect(button('Add delete to batch: if block known')).toBeEnabled());
	await click('Add delete to batch: if block known');
	await checked();
	expect(checks.map((c) => c.ifMatch)).toEqual(['"e1"', '"e7"']);
});

it('a queued parent removed in another tab frees the buttons', async () => {
	queue(queued);
	show();
	await screen.findByText('a;');
	await click('Add a block inside step 1');
	expect(button('+ block')).toBeDisabled();
	clear();
	await waitFor(() => expect(button('+ block')).toBeEnabled());
});

const HELD = 'Step 1 of the batch puts a block into a branch that this change moves or removes; remove that step first and queue it again afterwards';
const nestedInto = (parent: string, branch: unknown): BatchOp => ({ method: 'POST', path: `/v1/blocks/${parent}/blocks`, body: { kind: 'if', branch, id: `if=${UUID}88` }, form: `${UI}?edit=block` });
const twoElsifs = () => (list = [{ id: A, kind: 'if', expr_text: 'known', body: [{ text: 'a;' }], elsifs: [{ expr_text: 'first', body: [] }, { expr_text: 'second', body: [] }] }]);

it('an elsif cannot be moved while a queued block goes into it; moving it back frees the buttons', async () => {
	twoElsifs();
	queue(nestedInto(A, 'elsif/0'));
	show();
	await click('Edit if block known');
	await click('Move elsif 1 down');
	expect(screen.getByRole('alert')).toHaveTextContent(HELD);
	expect(button('Apply to draft')).toBeDisabled();
	expect(button('Add to batch')).toBeDisabled();
	await click('Move elsif 2 up');
	expect(screen.queryByRole('alert')).toBeNull();
	await type('Condition', 'other');
	expect(button('Apply to draft')).toBeEnabled();
	await click('Remove elsif 1');
	expect(screen.getByRole('alert')).toHaveTextContent(HELD);
});

it('a queued parent cannot lose the branch of its queued nested block in its step', async () => {
	const op: BatchOp = { ...queued, body: { kind: 'if', expr: { text: 'q' }, body: [], elsifs: [{ expr: { text: 'first' }, body: [] }, { expr: { text: 'second' }, body: [] }], id: Q } };
	queue(op);
	queue(nestedInto(Q, 'elsif/0'));
	show({ step: { n: 0, op, form: op.form! } });
	expect(button('Update step')).toBeEnabled();
	await click('Move elsif 1 down');
	expect(screen.getByRole('alert')).toHaveTextContent('Step 2 of the batch puts a block into a branch');
	expect(button('Update step')).toBeDisabled();
	await click('Move elsif 2 up');
	expect(button('Update step')).toBeEnabled();
});

it('the step edit of a change holds the branches of the nested creates of its block', async () => {
	twoElsifs();
	queue(change);
	queue(nestedInto(A, 'elsif/1'));
	show({ step: { n: 0, op: change, form: change.form! } });
	await click('Remove elsif 2');
	expect(screen.getByRole('alert')).toHaveTextContent('Step 2 of the batch puts a block into a branch');
	expect(button('Update step')).toBeDisabled();
});

it('a text change in the same branch can still be applied', async () => {
	twoElsifs();
	queue(nestedInto(A, 'elsif/0'));
	show();
	await click('Edit if block known');
	await type('elsif 1 condition', 'changed');
	await type('elsif 2 condition', 'changed too');
	expect(screen.queryByText(HELD)).toBeNull();
	expect(button('Apply to draft')).toBeEnabled();
});

it('adding a new elsif at the end is allowed', async () => {
	queue(nestedInto(A, 'elsif/0'));
	show();
	await click('Edit if block known');
	await click('+ elsif');
	expect(screen.queryByText(HELD)).toBeNull();
	expect(button('Apply to draft')).toBeEnabled();
});

it('an edit of the body is not queued after a nested create', async () => {
	queue(nestedInto(A, 5));
	show();
	await click('Edit if block known');
	await type('Condition', 'other');
	expect(button('Add to batch')).toBeEnabled();
	await type('Body line 1', 'b;');
	expect(button('Add to batch')).toBeDisabled();
	expect(screen.getByRole('alert')).toHaveTextContent('Step 1 of the batch puts a block inside this one; remove that step first, queue this change, then queue it again');
	expect(button('Apply to draft')).toBeEnabled();
});

it('a nested block is not queued into a branch when a queued step changes the branches', async () => {
	queue({ ...change, body: { elsifs: [] } });
	show();
	await click('Add a block inside if block known');
	await waitFor(() => expect(button('Add to batch')).toBeEnabled());
	await fireEvent.change(screen.getByLabelText('Branch'), { target: { value: 'elsif/0' } });
	expect(button('Add to batch')).toBeDisabled();
	expect(screen.getByRole('alert')).toHaveTextContent('Step 1 of the batch changes the branches of this block; stage the batch first, or remove that step');
});

/** holds the Stage check until release is called */
const holdCheck = () => {
	let release: () => void = () => {};
	const held = new Promise<void>((r) => (release = r));
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.url.includes('/batch/check')) await held;
		return inner(req);
	});
	return () => release();
};

it('the form is locked while the check runs', async () => {
	const release = holdCheck();
	show();
	await click('Edit if block known');
	await type('Condition', 'x');
	await click('Add to batch');
	for (const n of ['Apply to draft', 'Cancel', '+ elsif', 'Add line to Body']) expect(button(n)).toBeDisabled();
	expect(screen.getByLabelText('Condition')).toBeDisabled();
	release();
	await checked();
	expect(screen.queryByLabelText('Condition')).toBeNull();
});

it('a step form is locked while the check runs', async () => {
	const release = holdCheck();
	showStep(queued);
	await type('Condition', 'x');
	await click('Update step');
	expect(screen.getByLabelText('Condition')).toBeDisabled();
	expect(button('Cancel')).toBeDisabled();
	release();
	await waitFor(() => expect(screen.getByLabelText('Condition')).toBeEnabled());
});

it('Add to batch is off while Apply runs', async () => {
	let release: (r: Response) => void = () => {};
	writeReply = () => new Promise<Response>((r) => (release = r));
	show();
	await click('Edit if block known');
	await type('Condition', 'x');
	await apply();
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(button('Add to batch')).toBeDisabled();
	expect(button('Cancel')).toBeEnabled();
	release(Response.json({ status: 409, title: 'no' }, { status: 409 }));
	await waitFor(() => expect(button('Add to batch')).toBeEnabled());
});

it('Update step sends the ETag of the read; 412 offers Reload', async () => {
	checkStatus = 412;
	showStep(change);
	await screen.findByLabelText('Condition');
	await type('Condition', 'other');
	await click('Update step');
	expect(await screen.findByRole('button', { name: 'Reload (drops what you typed)' })).toBeVisible();
	expect(checks.map((c) => c.ifMatch)).toEqual(['"e1"']);
	list = [{ id: A, kind: 'if', expr_text: 'theirs', body: [{ text: 'theirs;' }] }];
	version = 7;
	checkStatus = 0;
	await click('Reload (drops what you typed)');
	await waitFor(() => expect(screen.getByLabelText('Body line 1')).toHaveValue('theirs;'));
	expect(screen.getByLabelText('Condition')).toHaveValue('queued');
	expect(screen.queryByRole('button', { name: 'Reload (drops what you typed)' })).toBeNull();
	await click('Update step');
	await waitFor(() => expect(checks.map((c) => c.ifMatch)).toEqual(['"e1"', '"e7"']));
});

it('opening, closing and adding a line keep the focus in the page', async () => {
	show();
	await click('+ block');
	await waitFor(() => expect(screen.getByLabelText('Block kind')).toHaveFocus());
	await click('Cancel');
	await waitFor(() => expect(button('+ block')).toHaveFocus());
	await click('Edit if block known');
	await waitFor(() => expect(screen.getByLabelText('Condition')).toHaveFocus());
	await click('Add line to Body');
	await waitFor(() => expect(screen.getByLabelText('Body line 2')).toHaveFocus());
	await click('Remove Body line 2');
	await waitFor(() => expect(button('Add line to Body')).toHaveFocus());
	await click('+ else');
	await waitFor(() => expect(screen.getByLabelText('else line 1')).toHaveFocus());
	await click('+ elsif');
	await waitFor(() => expect(screen.getByLabelText('elsif 2 condition')).toHaveFocus());
	await click('Cancel');
	await waitFor(() => expect(button('Edit if block known')).toHaveFocus());
	await click('Add a block inside if block known');
	await type('Condition', 'x');
	await apply();
	await waitFor(() => expect(button('Add a block inside if block known')).toHaveFocus());
});

// The branch is also named by the API's own text, so that one moved in the meantime is refused.
// The texts have spaces a re-typed or trimmed copy would lose.
const ELSIF = ' option host-name  =  "x" ';
const CASE = ' "a b" ';
const chains = {
	if: { list: { id: A, kind: 'if', expr_text: 'known', body: [], elsifs: [{ expr_text: 'first', body: [] }, { expr_text: ELSIF, body: [] }], else: { body: [] } }, name: 'if block known' },
	switch: { list: { id: A, kind: 'switch', expr_text: 'x', cases: [{ value_text: '"z"', body: [] }, { value_text: CASE, body: [] }], default: { body: [] } }, name: 'switch block x' }
};
const openNested = async (kind: 'if' | 'switch', branch: string) => {
	list = [chains[kind].list];
	show();
	await click(`Add a block inside ${chains[kind].name}`);
	await fireEvent.change(screen.getByLabelText('Branch'), { target: { value: branch } });
	await type('Condition', 'x');
};

for (const [kind, branch, text] of [['if', 'elsif/1', ELSIF], ['switch', 'cases/1', CASE]] as const) {
	it(`Apply to draft names the ${branch} branch by its text`, async () => {
		await openNested(kind, branch);
		await apply();
		await waitFor(() => expect(writes).toHaveLength(1));
		expect(writes[0].body).toMatchObject({ branch, branch_text: text });
	});

	it(`Add to batch names the ${branch} branch by its text`, async () => {
		await openNested(kind, branch);
		await add();
		expect(get(batch)[0].body).toMatchObject({ branch, branch_text: text });
	});
}

for (const [kind, branch] of [['if', ''], ['if', 'else'], ['switch', 'default']] as const) {
	it(`the branch "${branch}" has no text to send`, async () => {
		await openNested(kind, branch);
		await add();
		await click(`Add a block inside ${chains[kind].name}`);
		await fireEvent.change(screen.getByLabelText('Branch'), { target: { value: branch } });
		await apply();
		await waitFor(() => expect(writes).toHaveLength(1));
		for (const body of [get(batch)[0].body, writes[0].body]) {
			expect(body).toHaveProperty('branch', branch);
			expect(body).not.toHaveProperty('branch_text');
		}
	});
}

it('a nested block in a queued parent has no text of the API to send', async () => {
	queue({ ...queued, body: { kind: 'if', expr: { text: 'q' }, body: [], elsifs: [{ expr: { text: 'first' }, body: [] }], id: Q } });
	show();
	await click('Add a block inside step 1');
	await fireEvent.change(screen.getByLabelText('Branch'), { target: { value: 'elsif/0' } });
	await type('Condition', 'inner');
	await add();
	expect(get(batch)[1].body).toHaveProperty('branch', 'elsif/0');
	expect(get(batch)[1].body).not.toHaveProperty('branch_text');
});

it('step edit of a nested create keeps the text of its branch', async () => {
	showStep({ ...queued, path: `/v1/blocks/${A}/blocks`, body: { ...(queued.body as object), branch: 'elsif/0', branch_text: ELSIF } });
	await type('Condition', 'exists r');
	await click('Update step');
	await waitFor(() => expect(get(batch)[0].body).toMatchObject({ branch: 'elsif/0', branch_text: ELSIF, expr: { text: 'exists r' } }));
});

const MOVED = 'the branch at elsif/1 is not the one named';
const refusal = () => ({ status: 409, title: 'branch_changed', errors: [{ path: 'branch_text', message: MOVED }] });

it('a moved branch is said on Apply to draft', async () => {
	writeReply = () => Response.json(refusal(), { status: 409 });
	await openNested('if', 'elsif/1');
	await apply();
	expect(await screen.findByText(MOVED, { exact: false })).toBeVisible();
});

it('a moved branch is said on Add to batch', async () => {
	await openNested('if', 'elsif/1');
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes('/batch/check') ? Response.json(refusal(), { status: 409 }) : inner(req)));
	await waitFor(() => expect(button('Add to batch')).toBeEnabled());
	await fireEvent.click(button('Add to batch'));
	expect(await screen.findByText(MOVED, { exact: false })).toBeVisible();
	expect(get(batch)).toHaveLength(0);
});

it('blocks with the same kind and header are numbered in the order shown', async () => {
	const other = `if=${UUID}11`;
	const third = `if=${UUID}12`;
	list = [
		{ id: A, kind: 'if', expr_text: 'known', body: [] },
		{ id: other, kind: 'if', expr_text: 'static', body: [] },
		{ id: third, kind: 'if', expr_text: 'known', body: [] }
	];
	show();
	expect(await screen.findByRole('button', { name: 'Edit if block known (1 of 2)' })).toBeVisible();
	expect(button('Edit if block known (2 of 2)')).toBeVisible();
	expect(button('Delete if block known (2 of 2)')).toBeVisible();
	expect(button('Add a block inside if block known (2 of 2)')).toBeVisible();
	expect(button('Edit if block static')).toBeVisible();
});
