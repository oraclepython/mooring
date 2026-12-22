import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { problemOf } from '../api/client';
import { entityCall } from '../api/entity';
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

beforeEach(() => {
	list = [{ id: A, kind: 'if', expr_text: 'known', body: [{ text: 'a;' }], elsifs: [{ expr_text: 'static', body: [] }] }];
	nested = { id: N, kind: 'if', expr_text: 'inner', body: [{ text: 'old-inner;' }] };
	version = 1;
	nestedEtag = null;
	listReads = 0;
	writes = [];
	writeReply = () => Response.json({ effects: [], warnings: [] });
	listReply = null;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		const etag = `"e${version}"`;
		if (req.method === 'GET' && path === '/v1/global/blocks') {
			listReads++;
			return listReply ? listReply() : Response.json({ blocks: list }, { headers: { ETag: etag } });
		}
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
const show = () => render(BlocksTab, { base: '/v1/global', write });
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
