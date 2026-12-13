import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { checked } from '../../../lib/testing';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const st = vi.hoisted(() => ({ page: { params: { tab: 'options' } as Record<string, string>, url: new URL('http://x/config/global/options') } }));
vi.mock('$app/state', () => st);
const tab = (t: string) => {
	st.page.params = { tab: t };
	st.page.url = new URL(`http://x/config/global/${t}`);
};
import Page from './[tab]/+page.svelte';

const fixture = {
	options: [
		{ name: 'domain-name', op: 'option', value: '"lan.example"' },
		{ name: 'routers', op: 'option', value: '10.0.0.1' }
	],
	statements: [{ keyword: 'default-lease-time', text: 'default-lease-time 86400;' }],
	other: [{ kind: 'include', text: 'include "/etc/dhcp/x.conf";' }],
	etag: '"e1"',
	changed: true,
	effects: [],
	warnings: [],
	pre_existing: []
};

type Call = { method: string; path: string; ifMatch: string | null; body: unknown };
function mock(handler: (c: Call) => Response | undefined) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const text = await req.text();
		const c = { method: req.method, path: u.pathname, ifMatch: req.headers.get('If-Match'), body: text ? JSON.parse(text) : null };
		if (c.method === 'POST' && c.path === '/v1/draft/batch/check') return Response.json({ step: (c.body as { step: number }).step, warnings: [] });
		calls.push(c);
		if (c.method === 'GET' && c.path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (c.method === 'GET' && c.path === '/v1/global') return Response.json(fixture, { headers: { ETag: '"e1"' } });
		return handler(c) ?? new Response(null, { status: 500 });
	});
	return calls;
}
beforeEach(() => tab('options'));
afterEach(() => vi.unstubAllGlobals());

it('renders options, statements and read-only other items, each on its tab', async () => {
	mock(() => undefined);
	const { unmount } = render(Page);
	expect(await screen.findByText('domain-name')).toBeInTheDocument();
	expect(screen.getByText('"lan.example"')).toBeInTheDocument();
	unmount();
	unmount();
	tab('statements');
	const second = render(Page);
	expect(await screen.findByText('default-lease-time 86400;')).toBeInTheDocument();
	second.unmount();
	tab('other');
	render(Page);
	expect(await screen.findByText('include "/etc/dhcp/x.conf";')).toBeInTheDocument();
	expect(screen.getByText('Not edited by Mooring')).toBeInTheDocument();
});

it('editing an option PUTs it with the page ETag and takes the new ETag', async () => {
	const calls = mock((c) =>
		c.method === 'PUT'
			? Response.json({ ...fixture, options: [fixture.options[0], { name: 'routers', op: 'option', value: '10.0.0.254' }] }, { headers: { ETag: '"e2"' } })
			: undefined
	);
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	const input = screen.getByLabelText('Value of routers');
	await fireEvent.input(input, { target: { value: '10.0.0.254' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('10.0.0.254')).toBeInTheDocument();
	const put = calls.find((c) => c.method === 'PUT')!;
	expect(put.path).toBe('/v1/global/options/routers');
	expect(put.ifMatch).toBe('"e1"');
	expect(put.body).toEqual({ value: '10.0.0.254' });
	// the next write uses the new ETag
	await fireEvent.click(screen.getByRole('button', { name: 'Edit routers' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(2));
	expect(calls.filter((c) => c.method === 'PUT')[1].ifMatch).toBe('"e2"');
});

it('a 422 shows the message under that option only', async () => {
	mock((c) =>
		c.method === 'PUT'
			? Response.json({ type: 't', title: 'Refused', status: 422, errors: [{ path: 'value', code: 'bad', message: 'not an IP address' }] }, { status: 422 })
			: undefined
	);
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.input(screen.getByLabelText('Value of routers'), { target: { value: 'zzz' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('not an IP address')).toBeInTheDocument();
	expect(screen.getAllByText('not an IP address')).toHaveLength(1);
	expect(screen.getByText('"lan.example"')).toBeInTheDocument();
	expect(screen.getByLabelText('Value of routers')).toHaveValue('zzz');
});

it('a 412 says the draft changed and keeps the typed value', async () => {
	mock((c) => (c.method === 'PUT' ? Response.json({ type: 't', title: 'Precondition failed', status: 412 }, { status: 412 }) : undefined));
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.input(screen.getByLabelText('Value of routers'), { target: { value: '10.9.9.9' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText('The draft changed elsewhere — reload')).toBeInTheDocument();
	expect(screen.getByLabelText('Value of routers')).toHaveValue('10.9.9.9');
});

it('adds an option and a statement (own tabs), deleting needs a confirmation', async () => {
	const calls = mock((c) => Response.json(fixture, { headers: { ETag: '"e3"' } }));
	const first = render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: '+ option' }));
	await fireEvent.input(screen.getByLabelText('New option name'), { target: { value: 'ntp-servers' } });
	await fireEvent.input(screen.getByLabelText('New option value'), { target: { value: '10.0.0.5' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
	expect(calls.find((c) => c.method === 'PUT')!.path).toBe('/v1/global/options/ntp-servers');

	await fireEvent.click(await screen.findByRole('button', { name: 'Delete routers' }));
	expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
	expect(calls.find((c) => c.method === 'DELETE')!.path).toBe('/v1/global/options/routers');

	first.unmount();
	tab('statements');
	const second = render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: '+ statement' }));
	await fireEvent.click(screen.getByRole('button', { name: 'as text' }));
	await fireEvent.input(screen.getByLabelText('New statement'), { target: { value: 'default-lease-time 600;' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
	expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ statement: 'default-lease-time 600;' });

	second.unmount();
});

it('shows the write answer warnings and effects', async () => {
	mock((c) =>
		c.method === 'PUT'
			? Response.json(
					{
						...fixture,
						etag: '"e2"',
						changed: true,
						effects: [{ subject: 'global', key: 'routers', old: '10.0.0.1', new: '10.0.0.9', kind: 'changed' }],
						warnings: [{ check: 'L3-dns', subject: 'global', severity: 'warning', message: 'no DNS server set' }],
						pre_existing: []
					},
					{ headers: { ETag: '"e2"' } }
				)
			: undefined
	);
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/no DNS server set/)).toBeInTheDocument();
	expect(screen.getByText(/routers: 10\.0\.0\.1 → 10\.0\.0\.9/)).toBeInTheDocument();
});

it('412 offers Reload, which refetches and resets the page', async () => {
	let gets = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (req.method === 'GET' && u.pathname === '/v1/global') {
			gets++;
			return Response.json(gets === 1 ? fixture : { ...fixture, options: [{ name: 'routers', op: 'option', value: '10.7.7.7' }] }, { headers: { ETag: `"g${gets}"` } });
		}
		return Response.json({ type: 't', title: 'Precondition failed', status: 412 }, { status: 412 });
	});
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.input(screen.getByLabelText('Value of routers'), { target: { value: '10.9.9.9' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Reload' }));
	expect(await screen.findByText('10.7.7.7')).toBeInTheDocument();
	expect(gets).toBe(2);
});

it('a page without an ETag shows a problem and sends no write', async () => {
	const puts: (string | null)[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (req.method === 'GET' && u.pathname === '/v1/global') return Response.json(fixture);
		if (req.method === 'PUT') puts.push(req.headers.get('If-Match'));
		return new Response(null, { status: 500 });
	});
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/ETag could not be read/)).toBeInTheDocument();
	expect(puts).toEqual([]);
});

it('Add to batch on an option queues the PUT Apply would send, without calling the API', async () => {
	const { batch, clear } = await import('../../../lib/stores/batch');
	const { get } = await import('svelte/store');
	clear();
	const calls = mock(() => undefined);
	render(Page, { });
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.input(screen.getByLabelText('Value of routers'), { target: { value: '10.0.0.254' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ method: 'PUT', path: '/v1/global/options/routers', body: { value: '10.0.0.254' }, form: '/config/global/options?edit=option:routers' }]);
	expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
});

const OLD = 'default-lease-time 86400;';
const NEW = 'default-lease-time 3600;';
it('edits a statement in place', async () => {
	tab('statements');
	const calls = mock((c) => (c.method === 'POST' ? Response.json(fixture, { headers: { ETag: '"e2"' } }) : undefined));
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: `Edit statement ${OLD}` }));
	await fireEvent.input(screen.getByLabelText(`Statement ${OLD}`), { target: { value: NEW } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1));
	const post = calls.find((c) => c.method === 'POST')!;
	expect(post.path).toBe('/v1/global/statements');
	expect(post.body).toEqual({ statement: NEW, replace: OLD });
	expect(post.ifMatch).toBe('"e1"');
});

it('queues a statement edit', async () => {
	tab('statements');
	const { batch, clear } = await import('../../../lib/stores/batch');
	const { get } = await import('svelte/store');
	clear();
	const calls = mock(() => undefined);
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: `Edit statement ${OLD}` }));
	await fireEvent.input(screen.getByLabelText(`Statement ${OLD}`), { target: { value: NEW } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/global/statements', body: { statement: NEW, replace: OLD }, form: '/config/global/statements?edit=statement' }]);
	expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0);
});

it('Cancel on a statement edit restores the row without a request', async () => {
	tab('statements');
	const calls = mock(() => undefined);
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: `Edit statement ${OLD}` }));
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(screen.getByRole('button', { name: `Edit statement ${OLD}` })).toBeInTheDocument();
	expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0);
});
