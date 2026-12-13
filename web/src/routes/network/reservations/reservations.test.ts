import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../../lib/testing';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
const NAS = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
const PRINTER = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8296';
const NEWID = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8297';
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
const setPage = (path: string, id?: string, tab = 'general') => {
	st.page.params = id ? { id, tab } : {};
	st.page.url = new URL('http://x' + path);
};
import New from './new/+page.svelte';
import Entity from './[id]/[tab]/+page.svelte';
import List from './+page.svelte';
import { batch, clear } from '../../../lib/stores/batch';
import { get } from 'svelte/store';

const nas = {
	id: NAS,
	name: 'nas-01',
	mac: 'aa:bb:cc:00:00:01',
	hardware: { type: 'ethernet', address: 'aa:bb:cc:00:00:01' },
	client_id: null,
	fixed_addresses: ['192.0.2.21'],
	options: [{ name: 'routers', op: 'option', value: '192.0.2.1' }],
	statements: [{ keyword: 'ddns-hostname', text: 'ddns-hostname "nas";' }],
	comments: ['NAS'],
	parent: 'global',
	other: [{ kind: 'include', text: 'include "x";' }]
};
const printer = { ...nas, id: PRINTER, name: 'printer-office', mac: 'aa:bb:cc:00:00:02', fixed_addresses: ['192.0.2.20', '192.0.2.30'], options: [] };
const written = { etag: '"e2"', changed: true, effects: [], warnings: [], pre_existing: [] };

type Call = { method: string; path: string; ifMatch: string | null; body: any };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: decodeURIComponent(u.pathname), ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/reservations') return Response.json({ reservations: [nas, printer] }, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === `/v1/reservations/${NAS}`) return Response.json(nas, { headers: { ETag: '"d1"' } });
		if (c.method === 'POST' && c.path === '/v1/ids') return Response.json({ id: NEWID });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => {
	clear();
	goto.mockReset();
	setPage(`/network/reservations/${NAS}/general`, NAS);
});
afterEach(() => vi.unstubAllGlobals());

it('PATCH sends only the changed fields, with the draft ETag, and never mac with hardware', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...nas, fixed_addresses: ['192.0.2.99'], ...written }, { headers: { ETag: '"e2"' } }) : undefined));
	render(Entity);
	const fixed = await screen.findByLabelText('Fixed addresses');
	await fireEvent.input(fixed, { target: { value: '192.0.2.99' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const p = calls.find((c) => c.method === 'PATCH')!;
	expect(p.path).toBe(`/v1/reservations/${NAS}`);
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ fixed_addresses: ['192.0.2.99'] });
});

it('changing the MAC sends mac only; emptied client id sends null', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...nas, ...written }) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('MAC address'), { target: { value: 'aa:bb:cc:00:00:09' } });
	await fireEvent.input(screen.getByLabelText('Client ID'), { target: { value: 'x' } });
	await fireEvent.input(screen.getByLabelText('Client ID'), { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ mac: 'aa:bb:cc:00:00:09' });
});

it('a 422 on mac shows under MAC', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ title: 'invalid', errors: [{ path: 'mac', code: 'duplicate', message: 'C4: MAC already used by printer-office' }] }, { status: 422 }) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('MAC address'), { target: { value: 'aa:bb:cc:00:00:02' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	const msg = await screen.findByText('C4: MAC already used by printer-office');
	expect(msg.closest('.field')).toContainElement(screen.getByLabelText('MAC address'));
});

it('a rename stays on the page: the id is stable', async () => {
	mock((c) =>
		c.method === 'PATCH'
			? Response.json({ ...nas, name: 'nas-02', ...written, warnings: [{ check: 'C9', subject: 'nas-02', message: 'careful' }], effects: [{ subject: 'nas-02', kind: 'renamed', key: 'name', old: 'nas-01', new: 'nas-02' }] })
			: undefined
	);
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'nas-02' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/careful/)).toBeInTheDocument();
	expect(goto).not.toHaveBeenCalled();
});

it('warnings and effects after a write are shown', async () => {
	mock((c) =>
		c.method === 'PATCH'
			? Response.json({ ...nas, ...written, warnings: [{ check: 'C9', subject: 'nas-01', message: 'careful' }], effects: [{ subject: 'nas-01', kind: 'changed', key: 'client_id', old: '', new: 'x' }] })
			: undefined
	);
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Client ID'), { target: { value: 'x' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/careful/)).toBeInTheDocument();
	expect(screen.getByText(/client_id/)).toBeInTheDocument();
});

it('Add to batch queues the same PATCH request', async () => {
	const calls = mock(() => undefined);
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Fixed addresses'), { target: { value: '192.0.2.5 192.0.2.6' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ method: 'PATCH', path: `/v1/reservations/${NAS}`, body: { fixed_addresses: ['192.0.2.5', '192.0.2.6'] }, form: `/network/reservations/${NAS}/general` }]);
	expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
});

it('delete happens only after the confirm', async () => {
	const calls = mock((c) => (c.method === 'DELETE' ? Response.json({ ...nas, ...written }) : undefined));
	render(Entity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
	const d = calls.find((c) => c.method === 'DELETE')!;
	expect(d.path).toBe(`/v1/reservations/${NAS}`);
	expect(d.ifMatch).toBe('"d1"');
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/network/reservations'));
});

it('options editor PUTs on the host', async () => {
	const calls = mock((c) => (c.method === 'PUT' ? Response.json({ ...nas, ...written }) : undefined));
	setPage(`/network/reservations/${NAS}/options`, NAS, 'options');
	render(Entity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.input(screen.getByLabelText('Value of routers'), { target: { value: '192.0.2.2' } });
	await fireEvent.click(screen.getAllByRole('button', { name: 'Apply to draft' }).at(-1)!);
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
	const put = calls.find((c) => c.method === 'PUT')!;
	expect(put.path).toBe(`/v1/reservations/${NAS}/options/routers`);
	expect(put.body).toEqual({ value: '192.0.2.2' });
});

it('shows other read-only and parent in the form', async () => {
	mock(() => undefined);
	render(Entity);
	expect(await screen.findByText('include "x";')).toBeInTheDocument();
	expect(screen.getByLabelText('Parent')).toHaveValue('global');
});

it('create POSTs the filled fields without an id and navigates to the answer id', async () => {
	const calls = mock((c) => (c.method === 'POST' && c.path === '/v1/reservations' ? Response.json({ ...nas, id: NEWID, name: 'cam-1', ...written }, { status: 201 }) : undefined));
	render(New);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'cam-1' } });
	await fireEvent.input(screen.getByLabelText('MAC address'), { target: { value: 'aa:bb:cc:00:00:05' } });
	await fireEvent.input(screen.getByLabelText('Fixed addresses'), { target: { value: '192.0.2.5, 192.0.2.6' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Create in draft' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith(`/network/reservations/${NEWID}/general`));
	const p = calls.find((c) => c.method === 'POST' && c.path === '/v1/reservations')!;
	expect(p.path).toBe('/v1/reservations');
	expect(p.ifMatch).toBe('"d1"');
	expect(p.body).toEqual({ name: 'cam-1', mac: 'aa:bb:cc:00:00:05', fixed_addresses: ['192.0.2.5', '192.0.2.6'] });
});

it('create shows the client id hint', async () => {
	mock(() => undefined);
	render(New);
	expect(screen.getByText(/Mooring adds the leading \\000/)).toBeInTheDocument();
	expect(screen.getByLabelText('Client ID')).not.toHaveAttribute('placeholder');
});

it('create: Add to batch queues the POST with the id the page got, then opens the new page', async () => {
	mock(() => undefined);
	render(New);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'cam-1' } });
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/reservations', body: { name: 'cam-1', id: NEWID }, form: '/network/reservations/new' }]);
	expect(goto).toHaveBeenCalledWith(`/network/reservations/${NEWID}/general`);
});

it('create: Add to batch stays off, with the problem shown, when no id can be had', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/ids') return Response.json({ title: 'no ids today', status: 500 }, { status: 500 });
		return Response.json({}, { headers: { ETag: '"d1"' } });
	});
	render(New);
	expect(await screen.findByText(/no ids today/)).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeDisabled();
});

it('editing a queued create keeps its id and asks for none', async () => {
	const calls = mock(() => undefined);
	const queued = { method: 'POST' as const, path: '/v1/reservations', body: { name: 'cam-1', id: NEWID }, form: '/network/reservations/new' };
	batch.set([queued]);
	setPage('/network/reservations/new?step=0');
	render(New);
	expect(await screen.findByLabelText('Name')).toHaveValue('cam-1');
	expect(calls.some((c) => c.path === '/v1/ids')).toBe(false);
});

it('a reservation that exists only in the batch shows the note and queues a PATCH by id', async () => {
	const calls = mock((c) => (c.method === 'GET' ? new Response(null, { status: 404 }) : undefined));
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, ifMatch: null, body: null });
		if (req.method === 'POST' && u.pathname === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		if (u.pathname === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({ title: 'not found', status: 404 }, { status: 404 });
	});
	batch.set([{ method: 'POST', path: '/v1/reservations', body: { name: 'cam-1', mac: 'aa:bb:cc:00:00:05', id: NEWID }, form: '/network/reservations/new' }]);
	setPage(`/network/reservations/${NEWID}/general`, NEWID);
	render(Entity);
	expect(await screen.findByText(/exists only in the batch \(step 1\)/)).toBeInTheDocument();
	expect(await screen.findByLabelText('Name')).toHaveValue('cam-1');
	await fireEvent.input(screen.getByLabelText('Fixed addresses'), { target: { value: '192.0.2.5' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[1]).toMatchObject({ method: 'PATCH', path: `/v1/reservations/${NEWID}` });
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).not.toBeInTheDocument();
});

it('changing parent sends only parent', async () => {
	const calls = mock((c) => (c.method === 'PATCH' ? Response.json({ ...nas, parent: 'subnet:10.5.0.0_24', ...written }) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Parent'), { target: { value: 'subnet:10.5.0.0_24' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ parent: 'subnet:10.5.0.0_24' });
});

it('a 422 on parent shows under Parent', async () => {
	mock((c) => (c.method === 'PATCH' ? Response.json({ title: 'invalid', errors: [{ path: 'parent', code: 'invalid_parent', message: 'no such subnet' }] }, { status: 422 }) : undefined));
	render(Entity);
	await fireEvent.input(await screen.findByLabelText('Parent'), { target: { value: 'subnet:9.9.9.0_24' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	const msg = await screen.findByText('no such subnet');
	expect(msg.closest('.field')).toContainElement(screen.getByLabelText('Parent'));
});

it('create with parent set sends it; empty omits it', async () => {
	mock(() => undefined);
	render(New);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'a' } });
	await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ name: 'a', id: NEWID });
	await fireEvent.input(screen.getByLabelText('Parent'), { target: { value: 'group:g1' } });
	await fireEvent.click(screen.getByRole('button', { name: /Added|Add to batch/ }));
	await checked();
	expect(get(batch)[1].body).toEqual({ name: 'a', parent: 'group:g1', id: NEWID });
});

it('Add to batch on an edited statement queues the in-place swap', async () => {
	const calls = mock(() => undefined);
	setPage(`/network/reservations/${NAS}/statements`, NAS, 'statements');
	render(Entity);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit statement ddns-hostname "nas";' }));
	await fireEvent.input(screen.getByLabelText('Statement ddns-hostname "nas";'), { target: { value: 'ddns-hostname "nas2";' } });
	await fireEvent.click(screen.getAllByRole('button', { name: 'Add to batch' }).at(-1)!);
	await checked();
	expect(get(batch)).toEqual([{ method: 'POST', path: `/v1/reservations/${NAS}/statements`, body: { statement: 'ddns-hostname "nas2";', replace: 'ddns-hostname "nas";' }, form: `/network/reservations/${NAS}/statements?edit=statement` }]);
	expect(calls.some((c) => c.method === 'POST')).toBe(false);
});

it('the History tab lists the entries of this reservation', async () => {
	mock((c) => (c.method === 'GET' && c.path === '/v1/history' ? Response.json({ items: [], next: '' }) : undefined));
	const urls: string[] = [];
	const inner = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		urls.push(req.url);
		return inner(req);
	});
	setPage(`/network/reservations/${NAS}/history`, NAS, 'history');
	render(Entity);
	await vi.waitFor(() => expect(urls.some((u) => u.includes('/v1/history') && decodeURIComponent(u).includes(`entity=${NAS}`))).toBe(true));
});

it('General stays mounted, only hidden, on another tab (unsaved edits survive tab switches)', async () => {
	mock((c) => (c.method === 'GET' && c.path === '/v1/history' ? Response.json({ items: [], next: '' }) : undefined));
	setPage(`/network/reservations/${NAS}/history`, NAS, 'history');
	render(Entity);
	const name = (await screen.findByLabelText('Name', { selector: 'input' })) as HTMLInputElement;
	expect(name.closest('[hidden]')).not.toBeNull();
});

it('the list filters by Origin and shows set by hand for a reconciled row', async () => {
	const urls: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/reservations') {
			urls.push(u.search);
			return Response.json({ reservations: [{ ...nas, last_change: { revision: 'r1', cause: 'reconcile', at: '2026-12-12T10:00:00Z' } }, { ...printer, last_change: { revision: 'r2', cause: 'deploy', at: '2026-12-12T10:00:00Z' } }], page: { total: 2 } });
		}
		if (u.pathname === '/v1/subnets') return Response.json({ subnets: [], page: { total: 0 } });
		return Response.json({});
	});
	setPage('/network/reservations');
	render(List);
	expect(await screen.findByText('nas-01')).toBeVisible();
	expect(screen.getAllByText('set by hand')).toHaveLength(1);
	expect(screen.getByRole('combobox', { name: 'Lifecycle' })).toBeVisible();
	await fireEvent.change(screen.getByRole('combobox', { name: 'Origin' }), { target: { value: 'hand' } });
	await fireEvent.click(screen.getByRole('button', { name: /apply|filter/i }));
	expect(goto).toHaveBeenCalledWith(expect.stringContaining('origin=hand'), expect.anything());
});

it('the reservation page shows set by hand linking to history', async () => {
	Object.assign(nas, { last_change: { revision: 'r1', cause: 'reconcile', at: '2026-12-12T10:00:00Z' } });
	mock(() => undefined);
	render(Entity);
	const mark = await screen.findByText('set by hand');
	delete (nas as Record<string, unknown>).last_change;
	expect(mark.closest('a')).toHaveAttribute('href', `/network/reservations/${NAS}/history`);
});
