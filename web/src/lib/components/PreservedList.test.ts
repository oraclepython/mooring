import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import PreservedList from './PreservedList.svelte';
import { fmtTime } from '../time';

const copy = { id: 'p1', created: '2026-12-20T10:00:00Z', note: 'before the VLAN change', revision_id: 'r1', deployment_id: 'd1', rendered_sha256: 'x', size: 512000, leases_absent: false, intact: true, current: false };
const applied = { id: 'd9', revision_id: 'r1', status: 'applied', rendered_sha256: 'x', backup: 'bak-9', problems: [], started: '2026-12-20T11:00:00Z' };

type Call = { method: string; path: string; query: string; ifMatch: string | null; body: string };
type Opts = { copies?: unknown[]; total?: number; post?: () => Response | Promise<Response>; restore?: () => Response; del?: () => Response };

/** stub answers the preserved routes and the draft, and records every call. */
function stub(o: Opts = {}) {
	const calls: Call[] = [];
	const copies = [...(o.copies ?? [copy])];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		calls.push({ method: req.method, path: u.pathname, query: u.search, ifMatch: req.headers.get('If-Match'), body: req.method === 'POST' ? await req.text() : '' });
		if (u.pathname === '/v1/draft') return Response.json({ head: 'h', base: 'b', changes: [], effects: [], warnings: [], pre_existing: [] }, { headers: { ETag: '"h9"' } });
		if (u.pathname.endsWith('/restore')) return o.restore ? o.restore() : Response.json(applied, { status: 201 });
		if (req.method === 'POST') return o.post ? o.post() : Response.json(copy, { status: 201 });
		if (req.method === 'DELETE') {
			if (o.del) return o.del();
			copies.splice(0, 1);
			return new Response(null, { status: 204 });
		}
		if (u.pathname !== '/v1/preserved') return new Response(null, { status: 500 });
		const offset = Number(u.searchParams.get('offset'));
		return Response.json({ preserved: copies, page: { total: o.total ?? copies.length, offset, limit: 10 } });
	});
	return calls;
}
const sent = (calls: Call[], method: string) => calls.filter((c) => c.method === method);
const problem = (status: number, title: string) => () => Response.json({ type: 'about:blank', status, title }, { status, headers: { 'Content-Type': 'application/problem+json' } });
const lostAnswer = () => {
	throw new TypeError('network');
};
const rowButton = async (name: string) => within(await screen.findByRole('table')).getByRole('button', { name });
const dialog = () => screen.getByRole('dialog');

async function openForm(note: string) {
	await fireEvent.click(screen.getByRole('button', { name: 'Preserve current deployment' }));
	await fireEvent.input(screen.getByLabelText('Note'), { target: { value: note } });
}
async function restoreNow() {
	await fireEvent.click(await rowButton('Restore'));
	await fireEvent.click(within(dialog()).getByRole('button', { name: 'Restore' }));
}

it('says what it is and that nothing is preserved yet, asking for 10', async () => {
	const calls = stub({ copies: [] });
	render(PreservedList);
	expect(screen.getByRole('heading', { level: 2, name: 'Preserved' })).toBeInTheDocument();
	expect(screen.getByText('Complete copies that no clean-up removes. Only you can delete them.')).toBeInTheDocument();
	expect(await screen.findByText('Nothing preserved yet.')).toBeInTheDocument();
	expect(calls.map((c) => c.path + c.query)).toEqual(['/v1/preserved?limit=10&offset=0']);
	expect(screen.queryByRole('table')).toBeNull();
});

it('a row shows note, time, deployment link, size and intact', async () => {
	stub({ copies: [copy, { ...copy, id: 'p2', note: 'imported', deployment_id: undefined, size: 3 * 1024 * 1024 }] });
	render(PreservedList);
	const rows = within(await screen.findByRole('table')).getAllByRole('row');
	expect(rows).toHaveLength(3);
	expect(rows[1]).toHaveTextContent('before the VLAN change');
	expect(rows[1]).toHaveTextContent(fmtTime(copy.created, null));
	expect(within(rows[1]).getByRole('link', { name: 'd1' })).toHaveAttribute('href', '/operations/deployments/d1');
	expect(rows[1]).toHaveTextContent('500 KB');
	expect(rows[1]).toHaveTextContent('intact');
	expect(rows[1]).not.toHaveTextContent('current');
	expect(within(rows[2]).queryByRole('link')).toBeNull();
	expect(rows[2]).toHaveTextContent('none');
	expect(rows[2]).toHaveTextContent('3.0 MB');
});

it('a damaged copy is warned about, in the row and in its dialog', async () => {
	stub({ copies: [{ ...copy, intact: false, damage: 'dhcpd.conf: changed' }] });
	render(PreservedList);
	expect(await screen.findByText('damaged: dhcpd.conf: changed')).toHaveClass('warn');
	expect(screen.queryByText('intact')).toBeNull();
	await fireEvent.click(await rowButton('Restore'));
	expect(dialog()).toHaveTextContent("This copy is damaged (dhcpd.conf: changed). Restore uses Mooring's own data and still works; do not use the damaged file by hand.");
});

it('a copy without a leases file says so', async () => {
	stub({ copies: [{ ...copy, leases_absent: true }] });
	render(PreservedList);
	expect(await screen.findByText('no leases file')).toBeInTheDocument();
});

it('the current copy is marked and cannot be restored', async () => {
	stub({ copies: [{ ...copy, current: true }] });
	render(PreservedList);
	expect(await screen.findByText('current')).toBeInTheDocument();
	expect(await rowButton('Restore')).toBeDisabled();
	expect(await rowButton('Delete')).toBeEnabled();
});

it('an empty, blank or 201 character note is not sent; 200 is', async () => {
	const calls = stub({ copies: [] });
	render(PreservedList);
	await openForm('');
	expect(screen.getByLabelText('Note')).toHaveAttribute('placeholder', 'before the VLAN change');
	const form = screen.getByLabelText('Note').closest('form')!;
	for (const note of ['', '   ', 'n'.repeat(201)]) {
		await fireEvent.input(screen.getByLabelText('Note'), { target: { value: note } });
		expect(screen.getByRole('button', { name: 'Preserve' })).toBeDisabled();
		await fireEvent.submit(form);
	}
	expect(screen.getByText('At most 200 characters.')).toBeInTheDocument();
	expect(sent(calls, 'POST')).toEqual([]);
	await fireEvent.input(screen.getByLabelText('Note'), { target: { value: 'n'.repeat(200) } });
	await fireEvent.click(screen.getByRole('button', { name: 'Preserve' }));
	await vi.waitFor(() => expect(sent(calls, 'POST')).toHaveLength(1));
});

it('Preserve is locked while it runs, then reloads and says so', async () => {
	let answer!: (r: Response) => void;
	const calls = stub({ copies: [], post: () => new Promise<Response>((r) => (answer = r)) });
	render(PreservedList);
	await screen.findByText('Nothing preserved yet.');
	await openForm('  a note ');
	await fireEvent.click(screen.getByRole('button', { name: 'Preserve' }));
	expect(await screen.findByRole('button', { name: 'Preserving…' })).toBeDisabled();
	await vi.waitFor(() => expect(sent(calls, 'POST')).toHaveLength(1));
	expect(JSON.parse(sent(calls, 'POST')[0].body)).toEqual({ note: 'a note' });
	answer(Response.json(copy, { status: 201 }));
	expect(await screen.findByText('Preserved.')).toBeInTheDocument();
	expect(screen.queryByLabelText('Note')).toBeNull();
	await vi.waitFor(() => expect(sent(calls, 'GET')).toHaveLength(2));
});

it('a refused Preserve shows the problem and keeps the note', async () => {
	stub({ post: problem(409, 'a deployment is running') });
	render(PreservedList);
	await openForm('keep me');
	await fireEvent.click(screen.getByRole('button', { name: 'Preserve' }));
	expect(await screen.findByText('a deployment is running')).toBeInTheDocument();
	expect(screen.getByLabelText('Note')).toHaveValue('keep me');
	expect(screen.queryByText('Preserved.')).toBeNull();
});

it('Cancel closes the form', async () => {
	stub();
	render(PreservedList);
	await openForm('x');
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(screen.queryByLabelText('Note')).toBeNull();
});

it('the restore dialog shows what comes back by itself and what is by hand', async () => {
	stub();
	render(PreservedList);
	await fireEvent.click(await rowButton('Restore'));
	const d = dialog();
	expect(d).toHaveTextContent('Restore before the VLAN change?');
	const cells = within(within(d).getByRole('table'))
		.getAllByRole('row')
		.slice(1)
		.map((r) => within(r).getAllByRole('cell').map((c) => c.textContent));
	expect(cells).toEqual([
		['dhcpd.conf, with its TSIG keys', 'yes', ''],
		["Mooring's configuration data", 'yes', ''],
		['Backup of the file being replaced', 'yes', ''],
		['dhcpd test and restart', 'yes', ''],
		['dhcpd.leases', 'no', 'only if the current file is lost or damaged; stop dhcpd first'],
		["Mooring's database (history, settings, tokens)", 'no', 'only if the database is lost; stop Mooring first'],
		['.env, .env.leases, TLS key', 'no', 'not in the copy; use your own backup']
	]);
	expect(d).toHaveTextContent('The steps by hand are in RESTORE.txt, in <data folder>/preserved/p1/ on the server.');
	expect(d).toHaveTextContent('dhcpd restarts.');
	expect(d).not.toHaveTextContent('This copy is damaged');
});

it('Restore sends the POST with If-Match only after the dialog', async () => {
	const calls = stub();
	const onrestored = vi.fn();
	render(PreservedList, { onrestored });
	await fireEvent.click(await rowButton('Restore'));
	await fireEvent.click(within(dialog()).getByRole('button', { name: 'Cancel' }));
	expect(sent(calls, 'POST')).toEqual([]);
	await restoreNow();
	expect(await screen.findByText('Applied')).toBeInTheDocument();
	expect(sent(calls, 'POST').map((c) => [c.path, c.ifMatch])).toEqual([['/v1/preserved/p1/restore', '"h9"']]);
	expect(onrestored).toHaveBeenCalledOnce();
	await vi.waitFor(() => expect(calls.filter((c) => c.path === '/v1/preserved' && c.method === 'GET')).toHaveLength(2));
	expect(await rowButton('Restore')).toBeEnabled();
});

it('a lost restore answer is reported and Restore stays locked', async () => {
	stub({ restore: lostAnswer });
	render(PreservedList);
	await restoreNow();
	expect(await screen.findByText(/may or may not have run/)).toBeInTheDocument();
	expect(await rowButton('Restore')).toBeDisabled();
	expect(screen.queryByRole('button', { name: 'Back' })).toBeNull();
});

it('after a refused restore Back clears the failure and re-enables Restore', async () => {
	stub({ restore: problem(412, 'precondition failed') });
	render(PreservedList);
	await restoreNow();
	expect(await screen.findByText('precondition failed')).toBeInTheDocument();
	expect(await rowButton('Restore')).toBeDisabled();
	await fireEvent.click(screen.getByRole('button', { name: 'Back' }));
	expect(screen.queryByText('precondition failed')).toBeNull();
	expect(await rowButton('Restore')).toBeEnabled();
});

it('Delete is sent only when the typed text equals the note', async () => {
	const calls = stub();
	render(PreservedList);
	await fireEvent.click(await rowButton('Delete'));
	const d = dialog();
	expect(d).toHaveTextContent('Delete the preserved copy before the VLAN change? This cannot be undone.');
	const confirm = within(d).getByRole('button', { name: 'Delete' });
	const field = within(d).getByLabelText('Type the note to confirm');
	for (const typed of ['', 'before the VLAN chang', 'Before the VLAN change', 'before the VLAN change ']) {
		await fireEvent.input(field, { target: { value: typed } });
		expect(confirm).toBeDisabled();
	}
	expect(sent(calls, 'DELETE')).toEqual([]);
	await fireEvent.input(field, { target: { value: copy.note } });
	await fireEvent.click(confirm);
	expect(await screen.findByText('Nothing preserved yet.')).toBeInTheDocument();
	expect(sent(calls, 'DELETE').map((c) => c.path)).toEqual(['/v1/preserved/p1']);
	// the next dialog starts with an empty field
});

it('a refused Delete shows the problem and keeps the row', async () => {
	stub({ del: problem(409, 'busy') });
	render(PreservedList);
	await fireEvent.click(await rowButton('Delete'));
	await fireEvent.input(within(dialog()).getByLabelText('Type the note to confirm'), { target: { value: copy.note } });
	await fireEvent.click(within(dialog()).getByRole('button', { name: 'Delete' }));
	expect(await screen.findByText('busy')).toBeInTheDocument();
	expect(screen.getByRole('table')).toHaveTextContent(copy.note);
});

it('no pager at 10', async () => {
	stub({ total: 10 });
	render(PreservedList);
	await screen.findByRole('table');
	expect(screen.queryByRole('button', { name: 'Next' })).toBeNull();
});

it('a pager at 11 asks for the next 10', async () => {
	const calls = stub({ total: 11 });
	render(PreservedList);
	await fireEvent.click(await screen.findByRole('button', { name: 'Next' }));
	await vi.waitFor(() => expect(calls.at(-1)?.query).toBe('?limit=10&offset=10'));
	expect(await screen.findByText('11–11 of 11')).toBeInTheDocument();
});
