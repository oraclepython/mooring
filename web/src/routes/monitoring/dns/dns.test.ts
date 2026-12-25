import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './+page.svelte';
import { resetDns } from '../../../lib/stores/dns';
import { connectDrift } from '../../../lib/stores/drift';

const status = (writes: 'on' | 'off') => ({
	writes,
	gate: { open: true, reason: '' },
	zones: [{ name: 'lan.example.', server: '10.0.0.2', mode: 'transfer', updates: 'conditional', last_check: '2026-12-10T10:00:00Z', last_error: '' }],
	queue: { pending: 2, failing: 1, next_due: '' },
	last_sweep: ''
});
const fnd = (n: number, over: Record<string, unknown> = {}) => ({
	id: `f${n}`, zone: 'lan.example.', name: `host${n}`, type: 'A', value: `10.0.0.${n}`, kind: 'unattributed', detail: `detail${n}`,
	host_id: '', first_seen: '2026-12-09T10:00:00Z', last_seen: '2026-12-10T10:00:00Z', resolved_at: null, removable: false, ...over
});
type Call = { method: string; u: URL };
let calls: Call[] = [];
let writes: 'on' | 'off' = 'off';
let pages: Record<string, unknown> = {};
let removeAnswer: () => Response;
let delay: Record<string, Promise<void>> = {};
function stub() {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, u });
		if (u.pathname === '/v1/dns') return Response.json(status(writes));
		if (u.pathname === '/v1/dns/sweep') return Response.json({ job_id: 'j1' }, { status: 202 });
		if (u.pathname.endsWith('/remove')) return removeAnswer();
		if (u.pathname === '/v1/dns/findings') {
			const key = u.searchParams.get('zone') || '';
			await delay[key];
			return Response.json(pages[key] ?? { items: [], next: '' });
		}
		return new Response('?', { status: 500 });
	});
}
const findingCalls = () => calls.filter((c) => c.u.pathname === '/v1/dns/findings');
beforeEach(() => {
	calls = [];
	writes = 'off';
	pages = {};
	delay = {};
	removeAnswer = () => Response.json({ job_id: 'j2' }, { status: 202 });
	pg.url = new URL('http://x/monitoring/dns');
	vi.mocked(goto).mockReset();
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(String(to), pg.url);
	});
	resetDns();
	stub();
});

it('with writes off shows the note and disables Remove', async () => {
	pages = { '': { items: [fnd(1, { removable: true })], next: '' } };
	render(Page);
	expect(await screen.findByText('Report only: Mooring writes nothing to DNS until MOORING_DNS_WRITES=on.')).toBeInTheDocument();
	const b = await screen.findByRole('button', { name: 'Remove' });
	expect(b).toBeDisabled();
	expect(b).toHaveAttribute('title', 'Writes are off');
	expect(screen.getAllByText('lan.example.', { selector: 'td' })).toHaveLength(2);
	expect(screen.getByText('Gate: open')).toBeInTheDocument();
});

it('with writes on enables Remove on removable rows only', async () => {
	writes = 'on';
	pages = { '': { items: [fnd(1, { removable: true }), fnd(2)], next: '' } };
	render(Page);
	const b = await screen.findByRole('button', { name: 'Remove' });
	expect(b).toBeEnabled();
	expect(screen.getAllByRole('button', { name: 'Remove' })).toHaveLength(1);
	expect(screen.queryByText(/Report only/)).toBeNull();
});

it('filters build the query', async () => {
	render(Page);
	await vi.waitFor(() => expect(findingCalls()).toHaveLength(1));
	expect(findingCalls()[0].u.searchParams.get('open')).toBe('true');
	await fireEvent.change(screen.getByLabelText('Kind'), { target: { value: 'untracked' } });
	await fireEvent.input(screen.getByLabelText('Zone'), { target: { value: 'z.' } });
	await fireEvent.click(screen.getByLabelText('Open only'));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await vi.waitFor(() => expect(findingCalls()).toHaveLength(2));
	const q = findingCalls()[1].u.searchParams;
	expect(q.get('kind')).toBe('untracked');
	expect(q.get('zone')).toBe('z.');
	expect(q.get('open')).toBe('false');
});

const paged = (items: unknown[], total: number) => ({ items, next: '', page: { total, offset: 0, limit: 25, next: '' } });
const asked = (i: number) => Object.fromEntries(findingCalls().at(i)!.u.searchParams);

it('page 2 asks for offset 25 with the filters; Apply goes back to offset 0', async () => {
	pages = { '': paged([fnd(2)], 60), 'z.': paged([fnd(2)], 60) };
	pg.url = new URL('http://x/monitoring/dns?zone=z.&open=false');
	render(Page);
	await screen.findByText('host2');
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await vi.waitFor(() => expect(asked(-1)).toEqual({ zone: 'z.', open: 'false', limit: '25', offset: '25' }));
	await fireEvent.change(screen.getByLabelText('Kind'), { target: { value: 'untracked' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await vi.waitFor(() => expect(asked(-1)).toEqual({ kind: 'untracked', zone: 'z.', open: 'false', limit: '25', offset: '0' }));
	expect(goto).toHaveBeenLastCalledWith('/monitoring/dns?kind=untracked&zone=z.&open=false', { reset: false });
});

it('the address fills the inputs, and Back restores them', async () => {
	pg.url = new URL('http://x/monitoring/dns?kind=untracked&zone=z.&open=false');
	render(Page);
	const kind = () => (screen.getByLabelText('Kind') as HTMLSelectElement).value;
	const zone = () => (screen.getByLabelText('Zone') as HTMLInputElement).value;
	const open = () => (screen.getByLabelText('Open only') as HTMLInputElement).checked;
	expect([kind(), zone(), open()]).toEqual(['untracked', 'z.', false]);
	await vi.waitFor(() => expect(findingCalls()).toHaveLength(1));
	pg.url = new URL('http://x/monitoring/dns');
	await vi.waitFor(() => expect([kind(), zone(), open()]).toEqual(['', '', true]));
	await vi.waitFor(() => expect(asked(-1)).toEqual({ open: 'true', limit: '25', offset: '0' }));
});

it('drops a stale answer', async () => {
	let release!: () => void;
	delay = { '': new Promise<void>((r) => (release = r)) };
	pages = { '': { items: [fnd(1)], next: '' }, 'new.': { items: [fnd(2)], next: '' } };
	render(Page);
	await vi.waitFor(() => expect(findingCalls()).toHaveLength(1));
	await fireEvent.input(screen.getByLabelText('Zone'), { target: { value: 'new.' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	expect(await screen.findByText('host2')).toBeInTheDocument();
	release();
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByText('host1')).toBeNull();
	expect(screen.getByText('host2')).toBeInTheDocument();
});

it('Remove confirms, posts to the finding, and queues', async () => {
	writes = 'on';
	pages = { '': { items: [fnd(1, { removable: true })], next: '' } };
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
	expect(screen.getByText('Remove A host1 → 10.0.0.1 from DNS?')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));
	expect(await screen.findByText('Removal queued.')).toBeInTheDocument();
	const post = calls.find((c) => c.method === 'POST')!;
	expect(post.u.pathname).toBe('/v1/dns/findings/f1/remove');
	await vi.waitFor(() => expect(findingCalls().length).toBeGreaterThan(1));
});

it('a 409 on Remove shows the problem', async () => {
	writes = 'on';
	pages = { '': { items: [fnd(1, { removable: true })], next: '' } };
	removeAnswer = () => Response.json({ title: 'Finding is not open', status: 409, code: 'conflict' }, { status: 409 });
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));
	expect(await screen.findByText('Finding is not open')).toBeInTheDocument();
	expect(screen.queryByText('Removal queued.')).toBeNull();
});

it('Check now posts to /v1/dns/sweep', async () => {
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Check now' }));
	expect(await screen.findByText('Check queued.')).toBeInTheDocument();
	const post = calls.find((c) => c.method === 'POST')!;
	expect(post.u.pathname).toBe('/v1/dns/sweep');
});

it('an SSE dns event reloads status and findings', async () => {
	const listeners: Record<string, (() => void)[]> = {};
	const es = { addEventListener: (n: string, f: () => void) => (listeners[n] ??= []).push(f), close() {} } as unknown as EventSource;
	const close = connectDrift(() => es);
	render(Page);
	await vi.waitFor(() => expect(findingCalls()).toHaveLength(1));
	const before = calls.length;
	for (const f of listeners['dns']) f();
	await vi.waitFor(() => expect(findingCalls()).toHaveLength(2));
	expect(findingCalls()[1].u.search).toBe(findingCalls()[0].u.search);
	expect(calls.length).toBeGreaterThan(before + 1);
	expect(calls.filter((c) => c.u.pathname === '/v1/dns')).toHaveLength(2);
	close();
});

it('a later status answer is not overwritten by an earlier one resolving last', async () => {
	const { loadStatus, dnsStatus } = await import('../../../lib/stores/dns');
	const { get } = await import('svelte/store');
	let release!: () => void;
	const gate = new Promise<void>((r) => (release = r));
	let n = 0;
	vi.stubGlobal('fetch', async () => {
		const mine = ++n;
		if (mine === 1) await gate;
		return Response.json({ ...status(mine === 1 ? 'off' : 'on') });
	});
	const first = loadStatus();
	await loadStatus();
	release();
	await first;
	expect(get(dnsStatus)?.writes).toBe('on');
});

it('a remove 409 survives an SSE-triggered findings reload', async () => {
	writes = 'on';
	pages = { '': { items: [fnd(1, { removable: true })], next: '' } };
	removeAnswer = () => Response.json({ title: 'Finding is not open', status: 409, code: 'conflict' }, { status: 409 });
	const listeners: Record<string, (() => void)[]> = {};
	const es = { addEventListener: (n: string, f: () => void) => (listeners[n] ??= []).push(f), close() {} } as unknown as EventSource;
	const close = connectDrift(() => es);
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));
	await screen.findByText('Finding is not open');
	const n = findingCalls().length;
	for (const f of listeners['dns']) f();
	await vi.waitFor(() => expect(findingCalls().length).toBeGreaterThan(n));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.getByText('Finding is not open')).toBeInTheDocument();
	close();
});
