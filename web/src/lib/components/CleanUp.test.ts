import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import { operation } from '../stores/operations';
import CleanUp from './CleanUp.svelte';
import { fmtTime } from '../time';

const oldest = '2026-01-03T10:00:00Z';
const rules = { would_remove: 0, days: 90, keep: 10, max_months: 12, clock_behind: false };
const due = (n: number) => ({ ...rules, would_remove: n, oldest });
const problem = (status: number, title: string) => () => Response.json({ status, title }, { status, headers: { 'Content-Type': 'application/problem+json' } });
const lost = () => {
	throw new TypeError('network');
};

type Call = { method: string; path: string; query: string; body: string };
type Opts = { preview?: unknown; read?: () => Response; post?: () => Response | Promise<Response> };

/** stub answers the preview and the clean-up, and records every call. */
function stub(o: Opts = {}) {
	const calls: Call[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, query: u.search, body: req.method === 'POST' ? await req.text() : '' });
		if (u.pathname === '/v1/deployments/retention') return o.read ? o.read() : Response.json(o.preview ?? rules);
		if (u.pathname === '/v1/deployments/cleanup') return o.post ? o.post() : Response.json({ removed: 2, failed: [], clock_behind: false });
		return new Response(null, { status: 500 });
	});
	return calls;
}
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
	operation.set(null);
});
const posts = (calls: Call[]) => calls.filter((c) => c.method === 'POST');
const button = () => screen.getByRole('button', { name: 'Clean up now' });
const line = () => document.querySelector('p.rules')?.textContent?.replace(/\s+/g, ' ').trim();
async function lineShown(o: Opts) {
	stub(o);
	render(CleanUp);
	await waitFor(() => expect(line()).toBeTruthy());
	return line();
}
/** run clicks Clean up now and confirms. */
async function run(o: Opts) {
	const calls = stub({ preview: due(2), ...o });
	const oncleaned = vi.fn();
	render(CleanUp, { oncleaned });
	await fireEvent.click(button());
	await fireEvent.click(await screen.findByRole('button', { name: 'Clean up' }));
	return { calls, oncleaned };
}

it('says the rules, with a link to change them', async () => {
	expect(await lineShown({})).toBe('Deployments older than 90 days are removed; the current one and the 10 before it stay. After 12 months Clean up now removes all; automatic clean-ups still keep the current one and the 10 before it. Change');
	expect(screen.getByRole('link', { name: 'Change' })).toHaveAttribute('href', '/settings/mooring/retention');
});

it('says one day and one month in the singular', async () => {
	expect(await lineShown({ preview: { would_remove: 0, days: 1, keep: 1, max_months: 1 } })).toBe(
		'Deployments older than 1 day are removed; the current one and the 1 before it stay. After 1 month Clean up now removes all; automatic clean-ups still keep the current one and the 1 before it. Change'
	);
});

it('keep 0 names only the current one', async () => {
	expect(await lineShown({ preview: { ...rules, keep: 0, max_months: 0 } })).toBe('Deployments older than 90 days are removed; the current one stays. Change');
});

it('leaves out the normal rule at 0 days', async () => {
	expect(await lineShown({ preview: { ...rules, days: 0 } })).toBe('After 12 months Clean up now removes all; automatic clean-ups still keep the current one and the 10 before it. Change');
	cleanup();
	expect(await lineShown({ preview: { ...rules, days: 0, keep: 0 } })).toBe('After 12 months Clean up now removes all; automatic clean-ups still keep the current one. Change');
});

it('leaves out the hard limit at 0 months', async () => {
	expect(await lineShown({ preview: { ...rules, max_months: 0 } })).toBe('Deployments older than 90 days are removed; the current one and the 10 before it stay. Change');
});

it('says when no rule is set', async () => {
	expect(await lineShown({ preview: { ...rules, days: 0, max_months: 0 } })).toBe('No retention rule is set. Change');
});

it('a failed read of the rules is shown', async () => {
	stub({ read: problem(500, 'RULES-FAILED') });
	render(CleanUp);
	expect(await screen.findByText('RULES-FAILED')).toBeInTheDocument();
});

it('nothing due says so and sends no POST', async () => {
	const calls = stub();
	render(CleanUp);
	await fireEvent.click(button());
	expect(await screen.findByText('Nothing to clean up.')).toBeInTheDocument();
	expect(screen.queryByRole('dialog')).toBeNull();
	expect(posts(calls)).toEqual([]);
	expect(button()).toBeEnabled();
});

it('asks with the count and the oldest time, and sends nothing before the confirm', async () => {
	const calls = stub({ preview: due(2) });
	render(CleanUp);
	await fireEvent.click(button());
	expect(await screen.findByText(`Remove 2 deployments and their backup files? The oldest is from ${fmtTime(oldest, null)}. This cannot be undone. Preserved copies stay.`)).toBeInTheDocument();
	expect(button()).toBeDisabled();
	expect(posts(calls)).toEqual([]);
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
	expect(posts(calls)).toEqual([]);
	expect(button()).toBeEnabled();
});

it('asks about one deployment in the singular', async () => {
	stub({ preview: due(1) });
	render(CleanUp);
	await fireEvent.click(button());
	expect(await screen.findByText(/^Remove 1 deployment and its backup files\? /)).toBeInTheDocument();
});

it('a failed preview on the click shows its problem and asks nothing', async () => {
	let reads = 0;
	const calls = stub({ read: () => (reads++ === 0 ? Response.json(rules) : problem(500, 'PREVIEW-FAILED')()) });
	render(CleanUp);
	await waitFor(() => expect(line()).toBeTruthy());
	await fireEvent.click(button());
	expect(await screen.findByText('PREVIEW-FAILED')).toBeInTheDocument();
	expect(screen.queryByRole('dialog')).toBeNull();
	expect(posts(calls)).toEqual([]);
	expect(button()).toBeEnabled();
});

it('cleans up with a POST without body or query, says how many, and has the list read again', async () => {
	const { calls, oncleaned } = await run({});
	expect(await screen.findByText('Removed 2.')).toBeInTheDocument();
	expect(posts(calls)).toEqual([{ method: 'POST', path: '/v1/deployments/cleanup', query: '', body: '' }]);
	expect(calls.filter((c) => c.method === 'GET').map((c) => c.query)).toEqual(['', '']);
	expect(oncleaned).toHaveBeenCalledTimes(1);
	expect(button()).toBeEnabled();
});

it('is disabled while the clean-up runs', async () => {
	let answer: (r: Response) => void = () => {};
	await run({ post: () => new Promise<Response>((r) => (answer = r)) });
	expect(button()).toBeDisabled();
	answer(Response.json({ removed: 0, failed: [] }));
	await waitFor(() => expect(button()).toBeEnabled());
});

it('lists each deployment that stays', async () => {
	await run({ post: () => Response.json({ removed: 1, failed: [{ id: 'd1', reason: 'REASON-ONE' }, { id: 'd2', reason: 'REASON-TWO' }] }) });
	expect(await screen.findByText('Removed 1.')).toBeInTheDocument();
	expect(screen.getByText('d1: REASON-ONE; it stays and is tried again.')).toBeInTheDocument();
	expect(screen.getByText('d2: REASON-TWO; it stays and is tried again.')).toBeInTheDocument();
});

it('a 409 shows its problem and has the list read again', async () => {
	const { oncleaned } = await run({ post: problem(409, 'BUSY-TITLE') });
	expect(await screen.findByText('BUSY-TITLE')).toBeInTheDocument();
	expect(screen.queryByText(/^Removed/)).toBeNull();
	expect(oncleaned).toHaveBeenCalledTimes(1);
});

it('a lost answer says the clean-up may have run and has the list read again', async () => {
	const { oncleaned } = await run({ post: lost });
	expect(await screen.findByText('No answer from the API. The clean-up may have run; the list shows what is left.')).toBeInTheDocument();
	expect(oncleaned).toHaveBeenCalledTimes(1);
	expect(button()).toBeEnabled();
});

const behind = "Nothing is removed for now: a deployment is recorded later than the server's clock.";

it('a preview with the clock behind says why nothing goes, and sends no POST', async () => {
	const calls = stub({ preview: { ...rules, clock_behind: true } });
	render(CleanUp);
	await fireEvent.click(button());
	expect(await screen.findByText(behind)).toBeInTheDocument();
	expect(screen.queryByText('Nothing to clean up.')).toBeNull();
	expect(screen.queryByRole('dialog')).toBeNull();
	expect(posts(calls)).toEqual([]);
	expect(button()).toBeEnabled();
});

it('a clean-up answered with the clock behind says why, not how many', async () => {
	const { oncleaned } = await run({ post: () => Response.json({ removed: 0, failed: [], clock_behind: true }) });
	expect(await screen.findByText(behind)).toBeInTheDocument();
	expect(screen.queryByText(/^Removed/)).toBeNull();
	expect(oncleaned).toHaveBeenCalledTimes(1);
});

it('is disabled while an operation runs, and enabled after', async () => {
	stub();
	operation.set({ id: 'o1', kind: 'deployment', steps: [] });
	render(CleanUp);
	expect(button()).toBeDisabled();
	operation.set({ id: 'o1', kind: 'deployment', steps: [], result: { http_status: 201, body: {} } });
	await waitFor(() => expect(button()).toBeEnabled());
});
