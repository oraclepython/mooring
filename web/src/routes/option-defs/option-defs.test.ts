import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/option-defs') } }));
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
vi.mock('$app/state', () => st);
import List from './+page.svelte';
import SpaceNew from './spaces/new/+page.svelte';
import SpaceEntity from './spaces/[name]/+page.svelte';
import DefNew from './new/+page.svelte';
import DefEntity from './[key]/+page.svelte';
import { batch, clear } from '../../lib/stores/batch';
import { get } from 'svelte/store';

const space = { name: 'fw', code_width: 1, length_width: 1, hash_size: 0, comments: [] };
const def = { key: 'fw.vendor-id', space: 'fw', name: 'vendor-id', code: 7, format: 'unsigned integer 8', comments: [] };
const def2 = { key: 'dhcp.cisco-tftp', space: 'dhcp', name: 'cisco-tftp', code: 150, format: 'array of ip-address', comments: [] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url, 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		calls.push(c);
		const h = { headers: { ETag: '"d1"' } };
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, h);
		if (c.method === 'GET' && c.path === '/v1/option-spaces') return Response.json({ option_spaces: [space] }, h);
		if (c.method === 'GET' && c.path === '/v1/option-definitions') return Response.json({ option_definitions: [def, def2] }, h);
		if (c.method === 'GET' && c.path === '/v1/option-spaces/fw') return Response.json(space, h);
		if (c.method === 'GET' && c.path === '/v1/option-definitions/fw.vendor-id') return Response.json(def, h);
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

it('list shows space.name keys and create links', async () => {
	mock(() => undefined);
	render(List);
	expect(await screen.findByRole('link', { name: 'fw.vendor-id' })).toHaveAttribute('href', '/option-defs/fw.vendor-id');
	expect(await screen.findByRole('link', { name: 'dhcp.cisco-tftp' })).toBeInTheDocument();
	expect(await screen.findByRole('link', { name: 'fw' })).toHaveAttribute('href', '/option-defs/spaces/fw');
	expect(screen.getByRole('link', { name: '+ Space' })).toHaveAttribute('href', '/option-defs/spaces/new');
	expect(screen.getByRole('link', { name: '+ Definition' })).toHaveAttribute('href', '/option-defs/new');
});

it('new space omits empty numbers and sends If-Match', async () => {
	const calls = mock((c) => (c.method === 'POST' ? Response.json({ ...space, ...written }) : undefined));
	render(SpaceNew);
	await fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'fw' } });
	await fireEvent.input(screen.getByLabelText('Hash size'), { target: { value: '5' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
	const p = calls.find((c) => c.method === 'POST')!;
	expect(p.path).toBe('/v1/option-spaces');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ name: 'fw', hash_size: 5 });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/option-defs/spaces/fw'));
});

it('new space shows a 422 under the field its path names', async () => {
	mock((c) => (c.method === 'POST' ? Response.json({ title: 'invalid', errors: [{ path: 'code_width', message: 'must be 1, 2 or 4' }] }, { status: 422 }) : undefined));
	render(SpaceNew);
	await fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'fw' } });
	await fireEvent.input(screen.getByLabelText('Code width'), { target: { value: '3' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	expect(await screen.findByText('must be 1, 2 or 4')).toBeInTheDocument();
});

it('space edit sends only changed fields, name is read-only; Add to batch queues PATCH', async () => {
	st.page.params = { name: 'fw' };
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...space, hash_size: 9, ...written }) : undefined));
	render(SpaceEntity);
	const name = (await screen.findByLabelText('Name')) as HTMLInputElement;
	expect(name.readOnly).toBe(true);
	await fireEvent.input(screen.getByLabelText('Hash size'), { target: { value: '9' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)[0]).toMatchObject({ method: 'PATCH', path: '/v1/option-spaces/fw', body: { hash_size: 9 } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ hash_size: 9 });
});

it('space delete asks to confirm, then DELETEs with If-Match', async () => {
	st.page.params = { name: 'fw' };
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json({ ...space, ...written }) : undefined));
	render(SpaceEntity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
	expect(calls.find((c) => c.method === 'DELETE')!.ifMatch).toBe('"d1"');
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/option-defs'));
});

it('new definition defaults space to dhcp, offers declared spaces, requires code as a number', async () => {
	const calls = mock((c) => (c.method === 'POST' ? Response.json({ ...def, ...written }) : undefined));
	render(DefNew);
	const sel = (await screen.findByLabelText('Space')) as HTMLInputElement;
	expect(sel.value).toBe('dhcp');
	await vi.waitFor(() => expect([...document.querySelectorAll('#d-spaces option')].map((o) => (o as HTMLOptionElement).value)).toEqual(['dhcp', 'fw']));
	await fireEvent.input(sel, { target: { value: 'fw' } });
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'vendor-id' } });
	await fireEvent.input(screen.getByLabelText('Code'), { target: { value: '7' } });
	await fireEvent.input(screen.getByLabelText('Format'), { target: { value: 'unsigned integer 8' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	expect(get(batch)[0]).toMatchObject({ method: 'POST', path: '/v1/option-definitions', body: { space: 'fw', name: 'vendor-id', code: 7, format: 'unsigned integer 8' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
	expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ space: 'fw', name: 'vendor-id', code: 7, format: 'unsigned integer 8' });
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/option-defs/fw.vendor-id'));
});

it('new definition shows a 422 under code', async () => {
	mock((c) => (c.method === 'POST' ? Response.json({ title: 'invalid', errors: [{ path: 'code', message: 'code 7 is in use' }] }, { status: 422 }) : undefined));
	render(DefNew);
	await fireEvent.input(await screen.findByLabelText('Code'), { target: { value: '7' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	expect(await screen.findByText('code 7 is in use')).toBeInTheDocument();
});

it('definition edit: key/space/name read-only, PATCH sends changed code and format, path encoded', async () => {
	st.page.params = { key: 'fw.vendor-id' };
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
	expect(p.path).toBe('/v1/option-definitions/fw.vendor-id');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ code: 8, format: 'text' });
});

it('definition delete to batch queues DELETE', async () => {
	st.page.params = { key: 'fw.vendor-id' };
	mock(() => undefined);
	render(DefEntity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Add delete to batch' }));
	expect(get(batch)[0]).toMatchObject({ method: 'DELETE', path: '/v1/option-definitions/fw.vendor-id' });
});
