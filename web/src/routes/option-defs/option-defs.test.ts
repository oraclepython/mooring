import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../lib/testing';
const goto = vi.fn();
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/option-defs') } }));
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => st);
import List from './+page.svelte';
import SpaceNew from './spaces/new/+page.svelte';
import SpaceEntity from './spaces/[id]/+page.svelte';
import DefNew from './new/+page.svelte';
import DefEntity from './[id]/+page.svelte';
import { batch, clear, queue } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const SPID = 'option-space=01a2421f-1f6d-7173-ac8f-e711a9bf8340';
const DEFID = 'option-def=01a2421f-1f6d-7173-ac8f-e711a9bf8341';
const DEF2ID = 'option-def=01a2421f-1f6d-7173-ac8f-e711a9bf8342';
const NEWSPID = 'option-space=01a2421f-1f6d-7173-ac8f-e711a9bf8343';
const NEWDEFID = 'option-def=01a2421f-1f6d-7173-ac8f-e711a9bf8344';
const space = { id: SPID, name: 'fw', code_width: 1, length_width: 1, hash_size: 0, comments: [] };
const def = { id: DEFID, key: 'fw.vendor-id', space: 'fw', space_id: SPID, name: 'vendor-id', code: 7, format: 'unsigned integer 8', comments: [] };
const def2 = { id: DEF2ID, key: 'dhcp.cisco-tftp', space: 'dhcp', space_id: null, name: 'cisco-tftp', code: 150, format: 'array of ip-address', comments: [] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		// openapi-fetch percent-encodes the "=" of an id in a path value; the server decodes it.
		const c = { method: req.method, path: decodeURIComponent(u.pathname), ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		const h = { headers: { ETag: '"d1"' } };
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, h);
		if (c.method === 'GET' && c.path === '/v1/option-spaces') return Response.json({ option_spaces: [space] }, h);
		if (c.method === 'GET' && c.path === '/v1/option-definitions') return Response.json({ option_definitions: [def, def2] }, h);
		if (c.method === 'GET' && c.path === `/v1/option-spaces/${SPID}`) return Response.json(space, h);
		if (c.method === 'GET' && c.path === `/v1/option-definitions/${DEFID}`) return Response.json(def, h);
		if (c.method === 'POST' && c.path === '/v1/ids') return Response.json({ id: c.body.kind === 'option-space' ? NEWSPID : NEWDEFID });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => {
	clear();
	goto.mockReset();
	st.page.params = {};
});
afterEach(() => vi.unstubAllGlobals());

it('list shows space.name keys, id links and create links', async () => {
	mock(() => undefined);
	render(List);
	expect(await screen.findByRole('link', { name: 'fw.vendor-id' })).toHaveAttribute('href', `/option-defs/${DEFID}`);
	expect(await screen.findByRole('link', { name: 'dhcp.cisco-tftp' })).toBeInTheDocument();
	expect(await screen.findByRole('link', { name: 'fw' })).toHaveAttribute('href', `/option-defs/spaces/${SPID}`);
	expect(screen.getByRole('link', { name: '+ Space' })).toHaveAttribute('href', '/option-defs/spaces/new');
	expect(screen.getByRole('link', { name: '+ Definition' })).toHaveAttribute('href', '/option-defs/new');
});

it('new space omits empty numbers and sends If-Match', async () => {
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/option-spaces' ? Response.json({ ...space, ...written }) : undefined));
	render(SpaceNew);
	await fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'fw' } });
	await fireEvent.input(screen.getByLabelText('Hash size'), { target: { value: '5' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.path === '/v1/option-spaces')).toBe(true));
	const p = calls.find((c) => c.method === 'POST' && c.path === '/v1/option-spaces')!;
	expect(p.path).toBe('/v1/option-spaces');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ name: 'fw', hash_size: 5 });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/option-defs/spaces/${SPID}`));
});

it('new space shows a 422 under the field its path names', async () => {
	mock((c) => (c.method === 'POST' && c.path === '/v1/option-spaces' ? Response.json({ title: 'invalid', errors: [{ path: 'code_width', message: 'must be 1, 2 or 4' }] }, { status: 422 }) : undefined));
	render(SpaceNew);
	await fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'fw' } });
	await fireEvent.input(screen.getByLabelText('Code width'), { target: { value: '3' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	expect(await screen.findByText('must be 1, 2 or 4')).toBeInTheDocument();
});

it('space edit sends only changed fields, name is read-only; Add to batch queues PATCH', async () => {
	st.page.params = { id: SPID };
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...space, hash_size: 9, ...written }) : undefined));
	render(SpaceEntity);
	const name = (await screen.findByLabelText('Name')) as HTMLInputElement;
	expect(name.readOnly).toBe(true);
	await fireEvent.input(screen.getByLabelText('Hash size'), { target: { value: '9' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0]).toMatchObject({ method: 'PATCH', path: `/v1/option-spaces/${SPID}`, body: { hash_size: 9 } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ hash_size: 9 });
});

it('space delete asks to confirm, then DELETEs with If-Match', async () => {
	st.page.params = { id: SPID };
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json({ ...space, ...written }) : undefined));
	render(SpaceEntity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
	expect(calls.find((c) => c.method === 'DELETE')!.ifMatch).toBe('"d1"');
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/option-defs'));
});

it('new definition defaults space to dhcp, offers declared spaces, requires code as a number', async () => {
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/option-definitions' ? Response.json({ ...def, ...written }) : undefined));
	render(DefNew);
	const sel = (await screen.findByLabelText('Space')) as HTMLInputElement;
	expect(sel.value).toBe('dhcp');
	await vi.waitFor(() => expect([...document.querySelectorAll('#d-spaces option')].map((o) => (o as HTMLOptionElement).value)).toEqual(['dhcp', 'fw']));
	await fireEvent.input(sel, { target: { value: 'fw' } });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'vendor-id' } });
	await fireEvent.input(screen.getByLabelText('Code'), { target: { value: '7' } });
	await fireEvent.input(screen.getByLabelText('Format'), { target: { value: 'unsigned integer 8' } });
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.path === '/v1/option-definitions')).toBe(true));
	expect(calls.find((c) => c.method === 'POST' && c.path === '/v1/option-definitions')!.body).toEqual({ space: 'fw', name: 'vendor-id', code: 7, format: 'unsigned integer 8' });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/option-defs/${DEFID}`));
	// Add to batch queues the create with the id the page was given, and opens the new definition.
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0]).toMatchObject({ method: 'POST', path: '/v1/option-definitions', body: { space: 'fw', name: 'vendor-id', code: 7, format: 'unsigned integer 8', id: NEWDEFID } });
	expect(goto).toHaveBeenCalledWith(`/option-defs/${NEWDEFID}`);
});

it('a new option space page queues its create with the id it was given', async () => {
	mock(() => undefined);
	render(SpaceNew);
	await fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'fw' } });
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ form: '/option-defs/spaces/new', method: 'POST', path: '/v1/option-spaces', body: { name: 'fw', id: NEWSPID } }]);
	expect(goto).toHaveBeenCalledWith(`/option-defs/spaces/${NEWSPID}`);
});

it('a space and a definition that exist only in the batch show the batch-only state', async () => {
	queue({ form: '/option-defs/spaces/new', method: 'POST', path: '/v1/option-spaces', body: { name: 'qs', id: NEWSPID } });
	queue({ form: '/option-defs/new', method: 'POST', path: '/v1/option-definitions', body: { space: 'qs', name: 'qd', code: 3, format: 'text', id: NEWDEFID } });
	mock((c) => (c.method === 'GET' ? Response.json({ title: 'Not Found', status: 404 }, { status: 404 }) : undefined));
	st.page.params = { id: NEWSPID };
	const a = render(SpaceEntity);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('qs');
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
	a.unmount();
	st.page.params = { id: NEWDEFID };
	render(DefEntity);
	expect(await screen.findByText(/exists only in the batch \(step 2\)/)).toBeInTheDocument();
	expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('qs.qd');
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
});

it('new definition shows a 422 under code', async () => {
	mock((c) => (c.method === 'POST' && c.path === '/v1/option-definitions' ? Response.json({ title: 'invalid', errors: [{ path: 'code', message: 'code 7 is in use' }] }, { status: 422 }) : undefined));
	render(DefNew);
	await fireEvent.input(await screen.findByLabelText('Code'), { target: { value: '7' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	expect(await screen.findByText('code 7 is in use')).toBeInTheDocument();
});

it('definition edit: key/space/name read-only, PATCH sends changed code and format to the id path', async () => {
	st.page.params = { id: DEFID };
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...def, code: 8, ...written }) : undefined));
	render(DefEntity);
	const space = (await screen.findByLabelText('Space')) as HTMLInputElement;
	expect(space.readOnly).toBe(true);
	expect((screen.getByLabelText('Name') as HTMLInputElement).readOnly).toBe(true);
	await fireEvent.input(screen.getByLabelText('Code'), { target: { value: '8' } });
	await fireEvent.input(screen.getByLabelText('Format'), { target: { value: 'text' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe(`/v1/option-definitions/${DEFID}`);
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ code: 8, format: 'text' });
});

it('definition delete to batch queues DELETE', async () => {
	st.page.params = { id: DEFID };
	mock(() => undefined);
	render(DefEntity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Add delete to batch' }));
	await checked();
	expect(get(batch)[0]).toMatchObject({ method: 'DELETE', path: `/v1/option-definitions/${DEFID}` });
});
