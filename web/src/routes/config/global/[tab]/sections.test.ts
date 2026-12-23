import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
import Page from './+page.svelte';
import { load } from './+page';
import { resetCatalogue } from '../../../../lib/stores/catalogue';
import { mooring } from '../../../../lib/stores/mooring';

const global = {
	options: [
		{ name: 'routers', op: 'option', value: '10.0.0.1' },
		{ name: 'domain-name-servers', op: 'option', value: '10.0.0.2' }
	],
	statements: [
		{ keyword: 'default-lease-time', name: 'default-lease-time', value: '600', text: 'default-lease-time 600;', last_change: { revision: 'r1', cause: 'reconcile', at: '2026-12-12T10:00:00Z' } },
		{ keyword: 'ddns-updates', name: 'ddns-updates', value: 'on', text: 'ddns-updates on;', last_change: null },
		{ keyword: 'log-facility', name: 'log-facility', value: 'local7', text: 'log-facility local7;', last_change: null },
		{ keyword: 'foo-bar', name: 'foo-bar', value: '1', text: 'foo-bar 1;', last_change: null }
	],
	other: [{ kind: 'Verbatim', text: 'ddns-txt = "x"' }]
};
const note = (kind: string, name: string, text: string, occurrence = 0) => ({ kind, name, value: '', origin: 'here', from: null, note: text, occurrence });
const impact = {
	id: null,
	kind: 'global',
	notes: [
		note('parameter', 'default-lease-time', 'NOTE-LEASE'),
		note('parameter', 'ddns-updates', 'NOTE-DDNS'),
		note('option', 'routers', 'NOTE-ROUTERS'),
		note('verbatim', 'ddns-txt', 'NOTE-VERBATIM')
	]
};
const par = (name: string, section: string) => ({ name, kind: 'parameter', type: { kind: 'text' }, allowed: [], no_effect: [], repeatable: false, inherited: true, expression: false, meaning: '', sample: '', section });
const opt = (name: string, section: string) => ({ space: 'dhcp', name, code: 1, format: '', type: { kind: 'text' }, source: 'builtin', meaning: '', no_effect: [], section });
let calls: string[] = [];
beforeEach(() => {
	calls = [];
	resetCatalogue();
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		calls.push(path);
		if (path === '/v1/global/statements' && req.method === 'POST')
			return Response.json({ ...global, statements: global.statements.map((x) => ({ ...x, last_change: null })), effects: [], warnings: [{ check: 'C9', subject: 'global', message: 'WRITE-WARN' }] }, { headers: { ETag: '"g2"' } });
		if (path === '/v1/global') return Response.json(global, { headers: { ETag: '"g1"' } });
		if (path === '/v1/impact') return Response.json(impact);
		if (path === '/v1/catalogue/parameters')
			return Response.json({ parameters: [par('default-lease-time', 'leases'), par('ddns-updates', 'ddns'), par('log-facility', 'logging')] });
		if (path === '/v1/catalogue/options') return Response.json({ options: [opt('routers', 'other'), opt('domain-name-servers', 'other')] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => {
	cleanup();
	mooring.set(null);
	vi.unstubAllGlobals();
});
const at = (section: string) => {
	st.page.params = { tab: section };
	st.page.url = new URL(`http://x/config/global/${section}`);
};
const tabs = () => screen.getByRole('navigation', { name: 'Sections' });

it('leases shows its statement, note and the hand chip, not ddns-updates', async () => {
	at('leases');
	render(Page);
	expect(await screen.findByText('default-lease-time')).toBeVisible();
	expect(await screen.findByText('NOTE-LEASE')).toBeVisible();
	expect(screen.getByText('set by hand')).toBeVisible();
	expect(screen.queryByText('ddns-updates')).toBeNull();
});

it('ddns and logging show their statements', async () => {
	at('ddns');
	render(Page);
	expect(await screen.findByText('ddns-updates')).toBeVisible();
	expect(await screen.findByText('NOTE-DDNS')).toBeVisible();
	cleanup();
	at('logging');
	render(Page);
	expect(await screen.findByText('log-facility')).toBeVisible();
});

it('other shows unknown statements, options, and the verbatim text with its note', async () => {
	at('other');
	render(Page);
	expect(await screen.findByText('foo-bar')).toBeVisible();
	expect(screen.getByText('routers')).toBeVisible();
	expect(screen.getByText('domain-name-servers')).toBeVisible();
	expect(screen.getByText('ddns-txt = "x"')).toBeVisible();
	expect(await screen.findByText('NOTE-VERBATIM')).toBeVisible();
});

it('every statement and option appears in exactly one section', async () => {
	const names = ['default-lease-time', 'ddns-updates', 'log-facility', 'foo-bar', 'routers', 'domain-name-servers'];
	const seen: Record<string, number> = Object.fromEntries(names.map((n) => [n, 0]));
	for (const s of ['server', 'leases', 'ddns', 'logging', 'other']) {
		cleanup();
		at(s);
		render(Page);
		await screen.findByRole('heading', { name: 'Global settings' });
		await vi.waitFor(() => expect(calls.filter((c) => c === '/v1/catalogue/options').length).toBeGreaterThan(0));
		await new Promise((r) => setTimeout(r, 20));
		for (const n of names) seen[n] += document.querySelectorAll('code.name').length ? [...document.querySelectorAll('code.name')].filter((e) => e.textContent === n).length : 0;
	}
	for (const n of names) expect(seen[n], n).toBe(1);
});

it('tab counts match the placement', async () => {
	at('server');
	render(Page);
	await screen.findByRole('heading', { name: 'Global settings' });
	const count = async (label: string) => {
		const a = [...tabs().querySelectorAll('a')].find((x) => x.textContent?.startsWith(label))!;
		return a.querySelector('.c')?.textContent;
	};
	await vi.waitFor(async () => expect(await count('Other global settings')).toBe('4'));
	expect(await count('Server behaviour')).toBe('0');
	expect(await count('Leases')).toBe('1');
	expect(await count('Dynamic DNS')).toBe('1');
	expect(await count('Logging')).toBe('1');
	expect(tabs().querySelector('a[href="/config/global/ddns"]')).not.toBeNull();
});

it('an unknown section redirects to server and keeps the query', () => {
	expect.assertions(2);
	try {
		load({ params: { tab: 'nope' }, url: new URL('http://x/config/global/nope?x=1') });
	} catch (e) {
		const r = e as { status: number; location: string };
		expect(r.status).toBe(307);
		expect(r.location).toBe('/config/global/server?x=1');
	}
});

it('a write without an answer says it may or may not have been saved', async () => {
	const inner = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'POST') throw new TypeError('Failed to fetch');
		return inner(req);
	});
	at('leases');
	render(Page);
	expect(await screen.findByText('set by hand')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: '+ statement' }));
	await fireEvent.input(screen.getByLabelText('New statement parameter'), { target: { value: 'min-lease-time' } });
	await fireEvent.input(screen.getByLabelText('New statement value'), { target: { value: '30' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/may or may not have been saved/)).toBeVisible();
});

it('after a write the hand mark of an untouched item is still shown, with the answer\'s warnings', async () => {
	at('leases');
	render(Page);
	expect(await screen.findByText('set by hand')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: '+ statement' }));
	await fireEvent.input(screen.getByLabelText('New statement parameter'), { target: { value: 'min-lease-time' } });
	await fireEvent.input(screen.getByLabelText('New statement value'), { target: { value: '30' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/WRITE-WARN/)).toBeVisible();
	await vi.waitFor(() => expect(calls.filter((c) => c === '/v1/global').length).toBeGreaterThan(1));
	expect(await screen.findByText('set by hand')).toBeVisible();
});

it('repeated statements and verbatim lines each show their own note', async () => {
	const stmts = [...global.statements], other = [...global.other], notes = [...impact.notes];
	try {
		global.statements.push({ keyword: 'default-lease-time', name: 'default-lease-time', value: '300', text: 'default-lease-time 300;', last_change: null });
		global.other.push({ kind: 'Verbatim', text: 'ddns-txt = "y"' });
		impact.notes.push(note('parameter', 'default-lease-time', 'NOTE-LEASE-2', 1), note('verbatim', 'ddns-txt', 'NOTE-VERBATIM-2', 1));
		at('leases');
		render(Page);
		expect(await screen.findByText('NOTE-LEASE')).toBeVisible();
		expect(await screen.findByText('NOTE-LEASE-2')).toBeVisible();
		cleanup();
		at('other');
		render(Page);
		expect(await screen.findByText('NOTE-VERBATIM')).toBeVisible();
		expect(await screen.findByText('NOTE-VERBATIM-2')).toBeVisible();
	} finally {
		global.statements.splice(0, global.statements.length, ...stmts);
		global.other.splice(0, global.other.length, ...other);
		impact.notes.splice(0, impact.notes.length, ...notes);
	}
});

it('with impact_notes off, /v1/impact is not fetched and no note shows', async () => {
	mooring.set({ settings: { impact_notes: false } } as never);
	at('leases');
	render(Page);
	expect(await screen.findByText('default-lease-time')).toBeVisible();
	await new Promise((r) => setTimeout(r, 50));
	expect(calls).not.toContain('/v1/impact');
	expect(screen.queryByText('NOTE-LEASE')).toBeNull();
});

it('fetches /v1/impact once on open, and again when impact notes are turned back on', async () => {
	at('leases');
	render(Page);
	expect(await screen.findByText('default-lease-time')).toBeVisible();
	await new Promise((r) => setTimeout(r, 50));
	expect(calls.filter((c) => c === '/v1/impact').length).toBe(1);
	mooring.set({ settings: { impact_notes: false } } as never);
	await new Promise((r) => setTimeout(r, 20));
	mooring.set({ settings: { impact_notes: true } } as never);
	await new Promise((r) => setTimeout(r, 50));
	expect(calls.filter((c) => c === '/v1/impact').length).toBe(2);
});

const wrapFetch = (fn: (req: Request, path: string) => Response | Promise<Response> | undefined) => {
	const inner = globalThis.fetch;
	vi.stubGlobal('fetch', async (req: Request) => fn(req, new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname) ?? inner(req));
};
const later = () => {
	let go!: (r: Response) => void;
	const p = new Promise<Response>((res) => (go = res));
	return { p, go };
};
const addStatement = async (value: string) => {
	await fireEvent.click(screen.getByRole('button', { name: '+ statement' }));
	await fireEvent.input(screen.getByLabelText('New statement parameter'), { target: { value: 'min-lease-time' } });
	await fireEvent.input(screen.getByLabelText('New statement value'), { target: { value } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
};

it('a failed impact read drops the old notes and says so; Try again reads it', async () => {
	let broken = false;
	wrapFetch((_r, p) => (broken && p === '/v1/impact' ? new Response(null, { status: 500 }) : undefined));
	at('leases');
	render(Page);
	expect(await screen.findByText('NOTE-LEASE')).toBeVisible();
	broken = true;
	await addStatement('30');
	expect(await screen.findByText(/The effect notes could not be read/)).toBeVisible();
	expect(screen.queryByText('NOTE-LEASE')).toBeNull();
	broken = false;
	await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
	expect(await screen.findByText('NOTE-LEASE')).toBeVisible();
	expect(screen.queryByText(/The effect notes could not be read/)).toBeNull();
});

it('an older impact answer is dropped', async () => {
	let n = 0;
	const slow = later();
	wrapFetch((_r, p) => {
		if (p !== '/v1/impact') return undefined;
		return ++n === 1 ? slow.p : undefined;
	});
	at('leases');
	render(Page);
	expect(await screen.findByText('default-lease-time')).toBeVisible();
	await vi.waitFor(() => expect(n).toBe(1));
	mooring.set({ settings: { impact_notes: false } } as never);
	await new Promise((r) => setTimeout(r, 20));
	mooring.set({ settings: { impact_notes: true } } as never);
	expect(await screen.findByText('NOTE-LEASE')).toBeVisible();
	slow.go(Response.json({ id: null, kind: 'global', notes: [note('parameter', 'default-lease-time', 'NOTE-OLD')] }));
	await new Promise((r) => setTimeout(r, 50));
	expect(screen.queryByText('NOTE-OLD')).toBeNull();
	expect(screen.getByText('NOTE-LEASE')).toBeVisible();
});

it('an older global answer does not replace a write', async () => {
	let gets = 0;
	let posts = 0;
	const stale = later();
	const withLease = (v: string) => ({ ...global, statements: global.statements.map((x) => (x.name === 'default-lease-time' ? { ...x, value: v, text: `default-lease-time ${v};` } : x)) });
	wrapFetch((req, p) => {
		if (p === '/v1/global' && req.method === 'GET') {
			gets++;
			if (gets === 2) return stale.p;
			if (gets === 3) return Response.json(withLease('999'), { headers: { ETag: '"g3"' } });
		}
		if (p === '/v1/global/statements' && req.method === 'POST') {
			posts++;
			return Response.json({ ...withLease(posts === 1 ? '700' : '999'), effects: [], warnings: [] }, { headers: { ETag: `"p${posts}"` } });
		}
		return undefined;
	});
	at('leases');
	render(Page);
	expect(await screen.findByText('default-lease-time')).toBeVisible();
	await addStatement('30');
	await vi.waitFor(() => expect(gets).toBe(2));
	await addStatement('31');
	expect(await screen.findByText('999')).toBeVisible();
	stale.go(Response.json(withLease('600'), { headers: { ETag: '"old"' } }));
	await new Promise((r) => setTimeout(r, 50));
	expect(screen.queryByText('600')).toBeNull();
	expect(screen.getByText('999')).toBeVisible();
});

it('items do not show under Other while the catalogue loads', async () => {
	const slow = later();
	wrapFetch((_r, p) => (p === '/v1/catalogue/parameters' ? slow.p : undefined));
	at('other');
	render(Page);
	expect(await screen.findByText('Loading the settings catalogue…')).toBeVisible();
	await new Promise((r) => setTimeout(r, 50));
	expect(screen.queryByText('foo-bar')).toBeNull();
	expect(screen.queryByText('default-lease-time')).toBeNull();
	expect(tabs().querySelector('.c')).toBeNull();
	slow.go(Response.json({ parameters: [par('default-lease-time', 'leases'), par('ddns-updates', 'ddns'), par('log-facility', 'logging')] }));
	expect(await screen.findByText('foo-bar')).toBeVisible();
	await vi.waitFor(() => expect(screen.queryByText('default-lease-time')).toBeNull());
	expect(screen.queryByText('Loading the settings catalogue…')).toBeNull();
});

it('a failed catalogue says so and lists everything under Other', async () => {
	let broken = true;
	wrapFetch((_r, p) => (broken && p === '/v1/catalogue/parameters' ? new Response(null, { status: 500 }) : undefined));
	at('other');
	render(Page);
	expect(await screen.findByText(/settings catalogue could not be read/)).toBeVisible();
	expect(await screen.findByText('default-lease-time')).toBeVisible();
	expect(screen.getByText('foo-bar')).toBeVisible();
	broken = false;
	await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
	await vi.waitFor(() => expect(screen.queryByText(/settings catalogue could not be read/)).toBeNull());
	expect(await screen.findByText('foo-bar')).toBeVisible();
	await vi.waitFor(() => expect(screen.queryByText('default-lease-time')).toBeNull());
});

it('Try again after a failed catalogue keeps the editors mounted', async () => {
	let broken = true;
	const slow = later();
	wrapFetch((_r, p) => {
		if (p !== '/v1/catalogue/parameters') return undefined;
		return broken ? new Response(null, { status: 500 }) : slow.p;
	});
	at('other');
	render(Page);
	expect(await screen.findByText(/settings catalogue could not be read/)).toBeVisible();
	expect(await screen.findByText('foo-bar')).toBeVisible();
	broken = false;
	await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
	// the retry is pending: no loading text, the editors are still there
	expect(screen.queryByText('Loading the settings catalogue…')).toBeNull();
	expect(screen.getByText('foo-bar')).toBeVisible();
	slow.go(new Response(null, { status: 500 }));
});

it('skipped targets are named', async () => {
	wrapFetch((_r, p) => (p === '/v1/impact' ? Response.json({ ...impact, skipped: 3 }) : undefined));
	at('leases');
	render(Page);
	expect(await screen.findByText(/3 pools or reservations could not be evaluated/)).toBeVisible();
});

it('one skipped target is said in the singular', async () => {
	wrapFetch((_r, p) => (p === '/v1/impact' ? Response.json({ ...impact, skipped: 1 }) : undefined));
	at('leases');
	render(Page);
	expect(await screen.findByText('1 pool or reservation could not be evaluated; the notes leave it out.')).toBeVisible();
});
