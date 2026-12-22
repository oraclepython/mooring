import { cleanup, render, screen, waitFor, fireEvent } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { tick } from 'svelte';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../testing-page.svelte';
import Harness from './EntityPageHarness.svelte';
import GroupPage from '../../routes/config/groups/[id]/[tab]/+page.svelte';
import PeerPage from '../../routes/config/failover-peers/[id]/[tab]/+page.svelte';
import { batch, clear, queue } from '../stores/batch';
import { get } from 'svelte/store';

const G = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
let group: Record<string, unknown>;
let calls: { method: string; path: string; ifMatch: string | null }[];
let patchReply: () => Response;
beforeEach(() => {
	group = { id: G, name: 'phones', options: [{ name: 'routers', op: 'option', value: '1.1.1.1' }], statements: [], other: [] };
	calls = [];
	patchReply = () => Response.json({ ...group, effects: [], warnings: [{ check: 'C1', id: G, subject: 'phones', message: 'careful' }] });
	vi.mocked(goto).mockClear();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		calls.push({ method: req.method, path, ifMatch: req.headers.get('If-Match') });
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/groups/${G}` && req.method === 'GET') return Response.json(group);
		if (path === `/v1/groups/${G}` && req.method === 'PATCH') return patchReply();
		if (path === `/v1/groups/${G}` && req.method === 'DELETE') return Response.json({ effects: [], warnings: [] });
		if (path === `/v1/groups/${G}/blocks`) return Response.json({ blocks: [] });
		if (path === '/v1/classes') return Response.json({ classes: [] });
		return new Response(null, { status: 404 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: G, tab };
	pg.url = new URL(`http://x/config/groups/${G}/${tab}`);
};

it('loads the entity, shows the title and the tab row with counts', async () => {
	at('general');
	render(Harness);
	expect(await screen.findByRole('heading', { name: 'phones' })).toBeVisible();
	const nav = screen.getByRole('navigation', { name: 'Sections' });
	for (const l of ['General', 'Options', 'Statements', 'Blocks', 'Other', 'History']) expect(nav).toHaveTextContent(l);
	expect(nav.querySelector(`a[href="/config/groups/${G}/options"]`)).toHaveTextContent('1');
});

it('a 404 shows the problem', async () => {
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes('/draft') ? Response.json({}, { headers: { ETag: '"d1"' } }) : Response.json({ status: 404, title: 'no such group' }, { status: 404 })));
	at('general');
	render(Harness);
	expect(await screen.findByText(/no such group/)).toBeVisible();
});

it('a PATCH without an answer is returned to the form', async () => {
	patchReply = () => {
		throw new TypeError('Failed to fetch');
	};
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	expect(await screen.findByText(/may or may not have been saved/)).toBeVisible();
});

it('Save PATCHes with the ETag; the warning shows on General and clears on another tab', async () => {
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	expect(await screen.findByText(/careful/)).toBeVisible();
	const p = calls.find((c) => c.method === 'PATCH');
	expect(p).toMatchObject({ path: `/v1/groups/${G}`, ifMatch: '"d1"' });
	at('options');
	await tick();
	await waitFor(() => expect(screen.queryByText(/careful/)).toBeNull());
});

it('a PATCH problem is returned to the snippet', async () => {
	patchReply = () => Response.json({ status: 400, title: 'bad name' }, { status: 400 });
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	expect(await screen.findByText(/bad name/)).toBeVisible();
});

it('Delete asks, sends DELETE and goes to deleteTo', async () => {
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	expect(screen.getByText('Delete group phones?')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await waitFor(() => expect(goto).toHaveBeenCalledWith('/config/groups'));
	expect(calls.find((c) => c.method === 'DELETE')).toMatchObject({ path: `/v1/groups/${G}`, ifMatch: '"d1"' });
});

it('the other tab shows None when empty and the items otherwise', async () => {
	at('other');
	const r = render(Harness);
	expect(await screen.findByText('None')).toBeVisible();
	r.unmount();
	group.other = [{ kind: 'filename', text: 'pxe.0' }];
	render(Harness);
	expect(await screen.findByText('pxe.0')).toBeVisible();
});

it('the blocks tab fetches the blocks', async () => {
	at('blocks');
	render(Harness);
	await waitFor(() => expect(calls.some((c) => c.path === `/v1/groups/${G}/blocks`)).toBe(true));
});

const H = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8399';
it('an id change starts fresh: B shows its own parent, never the previous group', async () => {
	group = { ...group, parent: 'global' };
	const b = { id: H, name: 'cams', parent: 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8777', options: [], statements: [], other: [] };
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/groups/${H}` && req.method === 'GET') return Response.json(b);
		return inner(req);
	});
	at('general');
	render(Harness);
	await waitFor(() => expect(screen.getByLabelText('parent')).toHaveTextContent('global'));
	pg.params = { id: H, tab: 'general' };
	await tick();
	await waitFor(() => expect(screen.getByLabelText('parent')).toHaveTextContent('subnet='));
	expect(screen.getByRole('heading', { name: 'cams' })).toBeVisible();
});

it('an id change whose GET fails shows the problem and none of the previous data', async () => {
	group = { ...group, parent: 'global' };
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/groups/${H}`) return Response.json({ status: 404, title: 'no such group' }, { status: 404 });
		return inner(req);
	});
	at('general');
	render(Harness);
	expect(await screen.findByRole('heading', { name: 'phones' })).toBeVisible();
	pg.params = { id: H, tab: 'general' };
	await tick();
	expect(await screen.findByText(/no such group/)).toBeVisible();
	expect(screen.queryByRole('heading', { name: 'phones' })).toBeNull();
	expect(screen.queryByLabelText('parent')).toBeNull();
});

it('a slow answer for the old id arriving after the new one is dropped', async () => {
	const b = { id: H, name: 'cams', parent: 'global', options: [], statements: [], other: [] };
	let release: (r: Response) => void = () => {};
	const slowA = new Promise<Response>((r) => (release = r));
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/groups/${G}` && req.method === 'GET') return slowA;
		if (path === `/v1/groups/${H}` && req.method === 'GET') return Response.json(b);
		return inner(req);
	});
	at('general');
	render(Harness);
	await tick();
	pg.params = { id: H, tab: 'general' };
	expect(await screen.findByRole('heading', { name: 'cams' })).toBeVisible();
	release(Response.json(group));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.getByRole('heading', { name: 'cams' })).toBeVisible();
	expect(screen.queryByRole('heading', { name: 'phones' })).toBeNull();
});

it('a hand-reconciled entity shows a set by hand link to its history; a deploy does not', async () => {
	group = { ...group, last_change: { revision: 'r1', cause: 'reconcile', at: '2026-12-12T10:00:00Z' } };
	at('general');
	render(Harness);
	const mark = await screen.findByText('set by hand');
	expect(mark.closest('a')).toHaveAttribute('href', `/config/groups/${G}/history`);
	cleanup();
	group = { ...group, last_change: { revision: 'r2', cause: 'deploy', at: '2026-12-12T10:00:00Z' } };
	render(Harness);
	await screen.findByRole('heading', { name: 'phones' });
	expect(screen.queryByText('set by hand')).toBeNull();
});

// A PATCH on G that waits until released.
function slowPatch() {
	let release: (r: Response) => void = () => {};
	const held = new Promise<Response>((r) => (release = r));
	patchReply = () => held as unknown as Response;
	return (r: Response) => release(r);
}
function withH() {
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/groups/${H}` && req.method === 'GET') return Response.json({ id: H, name: 'cams', options: [], statements: [], other: [] });
		return inner(req);
	});
}
const flush = () => new Promise((r) => setTimeout(r, 30));

it('a write that ends after an id change does not touch the new entity', async () => {
	withH();
	const release = slowPatch();
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	pg.params = { id: H, tab: 'general' };
	expect(await screen.findByRole('heading', { name: 'cams' })).toBeVisible();
	release(Response.json({ ...group, effects: [], warnings: [{ check: 'C1', id: G, subject: 'phones', message: 'careful' }] }));
	await flush();
	expect(screen.getByRole('heading', { name: 'cams' })).toBeVisible();
	expect(screen.queryByText(/careful/)).toBeNull();
});

it('a write that fails after an id change is said on the new page', async () => {
	withH();
	const release = slowPatch();
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	pg.params = { id: H, tab: 'general' };
	await screen.findByRole('heading', { name: 'cams' });
	release(Response.json({ title: 'bad name' }, { status: 422 }));
	expect(await screen.findByText(/The change to phones was not saved: bad name/)).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
	expect(screen.queryByText(/was not saved/)).toBeNull();
});

it('an answer waits on the tab its write was started on', async () => {
	const release = slowPatch();
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	at('options');
	await tick();
	release(Response.json({ ...group, effects: [], warnings: [{ check: 'C1', id: G, subject: 'phones', message: 'careful' }] }));
	await flush();
	expect(screen.queryByText(/careful/)).toBeNull();
	at('general');
	expect(await screen.findByText(/careful/)).toBeVisible();
	at('options');
	await tick();
	at('general');
	await tick();
	expect(screen.queryByText(/careful/)).toBeNull();
});

it('a GET sent before a write does not replace its answer', async () => {
	const inner = fetch;
	let releaseGet: (r: Response) => void = () => {};
	let gets = 0;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === `/v1/groups/${G}` && req.method === 'GET' && ++gets === 2) return new Promise<Response>((r) => (releaseGet = r));
		return inner(req);
	});
	patchReply = () => Response.json({ ...group, name: 'phones2', effects: [], warnings: [] });
	at('general');
	render(Harness);
	await screen.findByRole('heading', { name: 'phones' });
	await fireEvent.click(screen.getByRole('button', { name: 'Reload' }));
	await waitFor(() => expect(gets).toBe(2));
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	expect(await screen.findByRole('heading', { name: 'phones2' })).toBeVisible();
	releaseGet(Response.json(group));
	await flush();
	expect(screen.getByRole('heading', { name: 'phones2' })).toBeVisible();
});

it('a write keeps last_change', async () => {
	group = { ...group, last_change: { revision: 'r1', cause: 'reconcile', at: '2026-12-12T10:00:00Z' } };
	patchReply = () => Response.json({ id: G, name: 'phones', options: [], statements: [], other: [], effects: [], warnings: [{ check: 'C1', id: G, subject: 'phones', message: 'careful' }] });
	at('general');
	render(Harness);
	await screen.findByText('set by hand');
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	await screen.findByText(/careful/);
	expect(screen.getByText('set by hand')).toBeVisible();
});

it('Cancel in the confirm sends nothing', async () => {
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	await flush();
	expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
	expect(goto).not.toHaveBeenCalled();
});

it('a missing draft ETag is shown for Save and for Delete', async () => {
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (new URL(req.url, 'http://x').pathname.endsWith('/v1/draft')) return Response.json({});
		return inner(req);
	});
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
	expect(await screen.findByText(/draft ETag could not be read/)).toBeVisible();
	cleanup();
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	expect(await screen.findByText(/draft ETag could not be read/)).toBeVisible();
	expect(calls.some((c) => c.method === 'PATCH' || c.method === 'DELETE')).toBe(false);
});

it('an option and a statement write go to their paths with the ETag', async () => {
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'PUT' || (req.method === 'POST' && path.endsWith('/statements'))) {
			calls.push({ method: req.method, path, ifMatch: req.headers.get('If-Match') });
			return Response.json({ ...group, effects: [], warnings: [] });
		}
		return inner(req);
	});
	at('options');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await waitFor(() => expect(calls.find((c) => c.method === 'PUT')).toMatchObject({ path: `/v1/groups/${G}/options/routers`, ifMatch: '"d1"' }));
	at('statements');
	await fireEvent.click(await screen.findByRole('button', { name: '+ statement' }));
	await fireEvent.click(screen.getByRole('button', { name: 'as text' }));
	await fireEvent.input(screen.getByLabelText('New statement'), { target: { value: 'authoritative;' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await waitFor(() => expect(calls.find((c) => c.method === 'POST')).toMatchObject({ path: `/v1/groups/${G}/statements`, ifMatch: '"d1"' }));
});

it('an unknown tab and a tab without scope say so', async () => {
	at('nope');
	render(Harness);
	expect(await screen.findByText('This group has no “nope” page.')).toBeVisible();
	cleanup();
	at('options');
	render(Harness, { scope: null });
	expect(await screen.findByText('A group takes no options.')).toBeVisible();
	cleanup();
	at('statements');
	render(Harness, { scope: null });
	expect(await screen.findByText('A group takes no statements.')).toBeVisible();
});

const allTabs = ['general', 'options', 'statements', 'blocks', 'other', 'history', 'queue'];

it('badge and subtitle show; the counted tab shows its number', async () => {
	at('general');
	render(Harness, { extras: true, tabs: allTabs });
	expect(await screen.findByText('chip phones')).toBeVisible();
	expect(screen.getByText('line phones')).toBeVisible();
	const nav = screen.getByRole('navigation', { name: 'Sections' });
	expect(nav.querySelector(`a[href="/config/groups/${G}/history"]`)).toHaveTextContent('7');
	expect(nav.querySelector(`a[href="/config/groups/${G}/queue"]`)).not.toHaveTextContent(/\d/);
});

it('header Delete works from another tab', async () => {
	at('options');
	render(Harness, { extras: true, tabs: allTabs });
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	expect(await screen.findByText('Delete group phones?')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.path === `/v1/groups/${G}`)).toBe(true));
});

it('a refused header Delete shows under the header on any tab', async () => {
	const ok = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => (req.method === 'DELETE' && req.url.includes('/groups/') ? Response.json({ status: 409, title: 'in use' }, { status: 409 }) : ok(req)));
	at('options');
	render(Harness, { extras: true, tabs: allTabs });
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
	expect(await screen.findByText(/in use/)).toBeVisible();
});

it('refresh reads the entity again and keeps typed text', async () => {
	at('queue');
	render(Harness, { extras: true, tabs: allTabs });
	const input = await screen.findByLabelText('typed');
	await fireEvent.input(input, { target: { value: 'abc' } });
	const gets = () => calls.filter((c) => c.method === 'GET' && c.path === `/v1/groups/${G}`).length;
	await waitFor(() => expect(gets()).toBe(1));
	await fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
	await waitFor(() => expect(gets()).toBe(2));
	expect(screen.getByLabelText('typed')).toHaveValue('abc');
});

const queuedGroup = () => {
	batch.set([
		{ method: 'POST', path: '/v1/groups', body: { id: G, name: 'new-g' } },
		{ method: 'PATCH', path: `/v1/groups/${G}`, body: { name: 'x' }, form: `/config/groups/${G}/general` }
	]);
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes('/draft') ? Response.json({}, { headers: { ETag: '"d1"' } }) : Response.json({ status: 404, title: 'no such group' }, { status: 404 })));
	at('general');
	pg.url = new URL(`http://x/config/groups/${G}/general?step=1`);
};

it('a queued step of a batch-only entity opens the form with editsQueued', async () => {
	queuedGroup();
	render(Harness, { extras: true, tabs: allTabs });
	expect(await screen.findByText('step yes')).toBeVisible();
	expect(screen.getByText('created new-g')).toBeVisible();
	expect(screen.queryByText(/exists only in the batch; remove it/)).toBeNull();
});

it('without editsQueued a step of a batch-only entity shows the BatchOnly note', async () => {
	queuedGroup();
	render(Harness);
	expect(await screen.findByText(/exists only in the batch; remove it/)).toBeVisible();
	expect(screen.queryByText(/step yes/)).toBeNull();
});

it('without extras Delete… is inside the form, one only', async () => {
	at('general');
	const { container } = render(Harness);
	await screen.findByRole('heading', { name: 'phones' });
	expect(screen.getAllByRole('button', { name: 'Delete…' })).toHaveLength(1);
	expect(container.querySelector('form')?.textContent).toContain('Delete…');
});

it('a failed load is said on every tab', async () => {
	const ok = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes(`/groups/${G}`) && !req.url.includes('/blocks') && req.method === 'GET' ? Response.json({ title: 'store closed' }, { status: 500 }) : ok(req)));
	at('options');
	render(Harness);
	expect(await screen.findByText(/store closed/)).toBeVisible();
	at('blocks');
	await tick();
	expect(await screen.findByText(/store closed/)).toBeVisible();
});

const onlyInBatch = (extra: Record<string, unknown>[] = []) => {
	batch.set([{ method: 'POST', path: '/v1/groups', body: { id: G, name: 'new-g' } }, ...(extra as never[])]);
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes('/draft') ? Response.json({}, { headers: { ETag: '"d1"' } }) : Response.json({ status: 404, title: 'no such group' }, { status: 404 })));
};

it('a queued option step of a batch-only entity shows the note on its tab', async () => {
	onlyInBatch([{ method: 'PUT', path: `/v1/groups/${G}/options/routers`, body: { op: 'option', value: '1.1.1.1' }, form: `/config/groups/${G}/options?edit=option:routers` }]);
	at('options');
	render(Harness);
	await screen.findAllByText(/exists only in the batch \(step 1\)/);
	expect(screen.getAllByText(/exists only in the batch \(step 1\)/).some((e) => !e.closest('[hidden]'))).toBe(true);
	batch.set([]);
});

it('the Options tab of a batch-only entity says so', async () => {
	onlyInBatch();
	at('options');
	render(Harness);
	await screen.findAllByText(/exists only in the batch \(step 1\)/);
	expect(screen.getAllByText(/exists only in the batch \(step 1\)/).some((e) => !e.closest('[hidden]'))).toBe(true);
	batch.set([]);
});

it('a save after a failed reload clears the load error', async () => {
	let gets = 0;
	const ok = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes(`/groups/${G}`) && !req.url.includes('/blocks') && req.method === 'GET' && ++gets === 2 ? Response.json({ title: 'store closed' }, { status: 500 }) : ok(req)));
	patchReply = () => Response.json({ ...group, effects: [], warnings: [] });
	at('general');
	render(Harness);
	await screen.findByRole('heading', { name: 'phones' });
	await fireEvent.click(screen.getByRole('button', { name: 'Reload' }));
	expect(await screen.findByText(/store closed/)).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(screen.queryByText(/store closed/)).toBeNull());
});

it('a slow blocks failure does not show on another tab', async () => {
	let release: (r: Response) => void = () => {};
	const ok = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes('/blocks') ? new Promise<Response>((r) => (release = r)) : ok(req)));
	at('blocks');
	render(Harness);
	await waitFor(() => expect(release).not.toBe(undefined));
	await screen.findByRole('heading', { name: 'phones' });
	at('other');
	await tick();
	release(Response.json({ title: 'blocks broke' }, { status: 500 }));
	await flush();
	expect(screen.queryByText(/blocks broke/)).toBeNull();
});

it('blocks say Loading… until they are read', async () => {
	let release: (r: Response) => void = () => {};
	const ok = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => (req.url.includes('/blocks') ? new Promise<Response>((r) => (release = r)) : ok(req)));
	at('blocks');
	render(Harness);
	expect(await screen.findByText('Loading…')).toBeVisible();
	release(Response.json({ blocks: [] }));
	await waitFor(() => expect(screen.queryByText('Loading…')).toBeNull());
});

it('Delete… is disabled while a delete runs', async () => {
	let release: (r: Response) => void = () => {};
	const ok = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => (req.method === 'DELETE' && req.url.includes('/groups/') ? new Promise<Response>((r) => ((release = r), calls.push({ method: 'DELETE', path: 'held', ifMatch: null }))) : ok(req)));
	at('general');
	render(Harness);
	await fireEvent.click(await screen.findByRole('button', { name: 'Delete…' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
	await waitFor(() => expect(calls.some((c) => c.path === 'held')).toBe(true));
	expect(screen.getByRole('button', { name: 'Delete…' })).toBeDisabled();
	release(Response.json({ effects: [], warnings: [] }));
	await waitFor(() => expect(goto).toHaveBeenCalled());
});

const B = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
function withBlocks(reply: () => Response | Promise<Response>) {
	const inner = fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (!req.url.includes('/blocks')) return inner(req);
		if (req.method === 'GET') return Response.json({ blocks: [{ id: B, kind: 'if', expr_text: 'known', body: [] }] }, { headers: { ETag: '"d1"' } });
		return reply();
	});
}
async function addBlock() {
	await fireEvent.click(await screen.findByRole('button', { name: '+ block' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
}

it('the warnings of a block write show on Blocks and the title stays', async () => {
	withBlocks(() => Response.json({ id: B, kind: 'if', effects: [], warnings: [{ check: 'C1', subject: 'block', message: 'careful' }] }));
	at('blocks');
	render(Harness);
	await addBlock();
	expect(await screen.findByText(/careful/)).toBeVisible();
	expect(screen.getByRole('heading', { name: 'phones' })).toBeVisible();
});

for (const back of [false, true]) {
	it(`a block write refused after the tab was left${back ? ' and shown again' : ''} is said`, async () => {
		let release: (r: Response) => void = () => {};
		let sent = false;
		withBlocks(() => new Promise<Response>((r) => ((release = r), (sent = true))));
		at('blocks');
		render(Harness);
		await screen.findByRole('heading', { name: 'phones' });
		await addBlock();
		await waitFor(() => expect(sent).toBe(true));
		at('other');
		await tick();
		if (back) {
			at('blocks');
			await tick();
		}
		release(Response.json({ status: 409, title: 'refused late' }, { status: 409 }));
		expect(await screen.findByText('The change to phones was not saved: refused late')).toBeVisible();
	});
}

it('a block can be queued for a group that is only in the batch', async () => {
	const made = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
	const sent: { ifMatch: string | null }[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === '/v1/ids') return Response.json({ id: made });
		if (path === '/v1/draft/batch/check') {
			sent.push({ ifMatch: req.headers.get('If-Match') });
			return Response.json({ step: 1, warnings: [] });
		}
		return Response.json({ status: 404, title: 'no such group' }, { status: 404 });
	});
	clear();
	queue({ method: 'POST', path: '/v1/groups', body: { id: G, name: 'new-g' }, form: '/config/groups/new' });
	at('blocks');
	render(Harness);
	expect((await screen.findAllByText(/exists only in the batch \(step 1\)/)).some((e) => !e.closest('[hidden]'))).toBe(true);
	await fireEvent.click(await screen.findByRole('button', { name: '+ block' }));
	expect(screen.queryByText(/no such group/)).toBeNull();
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).toBeNull();
	await fireEvent.input(screen.getByLabelText('Condition'), { target: { value: 'x' } });
	await waitFor(() => expect(screen.getByRole('button', { name: 'Add to batch' })).toBeEnabled());
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await waitFor(() => expect(get(batch)).toHaveLength(2));
	expect(get(batch)[1]).toMatchObject({ method: 'POST', path: `/v1/groups/${G}/blocks`, body: { id: made }, form: `/config/groups/${G}/blocks?edit=block` });
	expect(sent).toEqual([{ ifMatch: '"d1"' }]);

	// Edit step on the same page: the form, without the note of a block that cannot be read.
	pg.url = new URL(`http://x/config/groups/${G}/blocks?edit=block&step=1`);
	expect(await screen.findByRole('button', { name: 'Update step' })).toBeVisible();
	expect(screen.getByLabelText('Condition')).toHaveValue('x');
	expect(screen.queryByText(/exists only in the batch; remove it/)).toBeNull();
});

/** the page of an entity that the draft does not have and the batch creates */
const queuedPage = (collection: string, id: string, body: Record<string, unknown>) => {
	vi.stubGlobal('fetch', async () => Response.json({ status: 404, title: 'not there' }, { status: 404 }));
	clear();
	queue({ method: 'POST', path: `/v1/${collection}`, body: { id, ...body } });
	pg.params = { id, tab: 'general' };
	pg.url = new URL(`http://x/config/${collection}/${id}/general`);
};

it('the page of a queued group shows its queued name', async () => {
	queuedPage('groups', G, { name: 'new-g' });
	const r = render(GroupPage);
	expect(await screen.findByRole('heading', { level: 1, name: 'new-g' })).toBeVisible();
	r.unmount();
	queuedPage('groups', G, {});
	render(GroupPage);
	expect(await screen.findByRole('heading', { level: 1, name: '(anonymous group)' })).toBeVisible();
});

it('the page of a queued failover peer shows its queued name', async () => {
	queuedPage('failover-peers', 'failover-peer=01a2421f-1f6d-7173-ac8f-e711a9bf8321', { name: 'fp' });
	render(PeerPage);
	expect(await screen.findByRole('heading', { level: 1, name: 'fp' })).toBeVisible();
});
