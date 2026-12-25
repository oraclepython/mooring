import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
import Page from './+page.svelte';
import { mooring } from '../../../../lib/stores/mooring';

const settings = {
	impact_notes: true, page_size: 50, time_display: 'local', session_idle_minutes: 60, session_max_hours: 24,
	drift_safety_poll: false, drift_safety_poll_seconds: 300, restart_wait_seconds: 10, leases_stale_minutes: 15, leases_debounce_ms: 2000, leases_safety_net_seconds: 300,
	dns_writes: false, dns_sweep_hours: 24, history_days: 90, lease_history_days: 30, audit_retention_days: 0, audit_prune_hours: 24,
	deployment_days: 90, deployment_keep: 10, deployment_max_months: 12
};
const origin = Object.fromEntries(Object.keys(settings).map((k) => [k, 'default']));
origin.page_size = 'saved';
origin.time_display = 'environment';

type Call = { method: string; path: string; search: string; ifMatch: string | null; body: unknown };
let calls: Call[] = [];
let patchAnswer: () => Response;
let previewAnswer: () => Response;
beforeEach(() => {
	calls = [];
	mooring.set(null);
	previewAnswer = () => Response.json({ would_remove: 0, days: 90, keep: 10, max_months: 12, clock_behind: false });
	patchAnswer = () => Response.json({ settings, origin, version: 4, warnings: ['WARN-ONE'] }, { headers: { ETag: '"v4"' } });
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const body = req.method === 'PATCH' ? await req.json() : null;
		calls.push({ method: req.method, path: u.pathname, search: u.search, ifMatch: req.headers.get('If-Match'), body });
		if (u.pathname === '/v1/settings/mooring' && req.method === 'GET') return Response.json({ settings, origin, version: 3 }, { headers: { ETag: '"v3"' } });
		if (u.pathname === '/v1/settings/mooring' && req.method === 'PATCH') return patchAnswer();
		if (u.pathname === '/v1/deployments/retention') return previewAnswer();
		if (u.pathname === '/v1/settings/host')
			return Response.json({ items: [{ name: 'listen', value: ':8080', env: 'MOORING_LISTEN' }, { name: 'tls_hosts', value: ['a.example', 'b.example'], env: 'MOORING_TLS_HOSTS' }, { name: 'sock', value: null, env: 'MOORING_SOCK' }] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});
const at = (section: string) => {
	st.page.params = { section };
	st.page.url = new URL(`http://x/settings/mooring/${section}`);
};

it('interface shows its three fields with origin chips', async () => {
	at('interface');
	render(Page);
	expect(await screen.findByLabelText('Impact notes')).toBeTruthy();
	const size = (await screen.findByLabelText('Default page size')) as HTMLSelectElement;
	expect(size.value).toBe('50');
	expect(screen.getByLabelText('Time display')).toBeTruthy();
	expect(screen.getByText('saved')).toBeTruthy();
	expect(screen.getByText('from environment')).toBeTruthy();
	expect(screen.getAllByText('default').length).toBe(1);
});

it('Check sends a dry run with If-Match, Save sends the same body for real', async () => {
	at('interface');
	render(Page);
	const size = (await screen.findByLabelText('Default page size')) as HTMLSelectElement;
	await fireEvent.change(size, { target: { value: '100' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Check' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	const dry = calls.find((c) => c.method === 'PATCH')!;
	expect(dry.search).toContain('dry_run=true');
	expect(dry.ifMatch).toBe('"v3"');
	expect(dry.body).toEqual({ page_size: 100 });
	expect(await screen.findByText('WARN-ONE')).toBeTruthy();
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(calls.filter((c) => c.method === 'PATCH').length).toBe(2));
	const real = calls.filter((c) => c.method === 'PATCH')[1];
	expect(real.search).not.toContain('dry_run');
	expect(real.body).toEqual({ page_size: 100 });
});

it('turning on dns_writes asks first; cancel sends nothing', async () => {
	at('lifecycle-dns');
	render(Page);
	await fireEvent.click(await screen.findByLabelText('DNS writes'));
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	expect(await screen.findByText('Turn on DNS writes? Mooring will add and remove records in the zones it manages.')).toBeTruthy();
	expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	await fireEvent.click(await screen.findByRole('button', { name: 'Confirm' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ dns_writes: true });
});

it('a 422 shows its message under the field', async () => {
	patchAnswer = () =>
		Response.json({ status: 422, title: 'invalid_setting', errors: [{ path: 'session_idle_minutes', message: 'IDLE-TOO-SMALL' }] }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } });
	at('sessions');
	render(Page);
	const idle = (await screen.findByLabelText('Idle timeout (minutes)')) as HTMLInputElement;
	await fireEvent.input(idle, { target: { value: '1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Check' }));
	expect(await screen.findByText('IDLE-TOO-SMALL')).toBeTruthy();
});

it('host section lists the values, arrays joined, null as a dash', async () => {
	at('host');
	render(Page);
	expect(await screen.findByText(':8080')).toBeTruthy();
	expect(screen.getByText('a.example, b.example')).toBeTruthy();
	expect(screen.getByText('MOORING_TLS_HOSTS')).toBeTruthy();
	expect(screen.getByText('—')).toBeTruthy();
	expect(screen.getByText(/need a restart to change/)).toBeTruthy();
});

it('Save and Check with nothing changed send nothing', async () => {
	at('interface');
	render(Page);
	await screen.findByLabelText('Default page size');
	await fireEvent.click(screen.getByRole('button', { name: 'Check' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	expect(await screen.findByText('Nothing changed.')).toBeTruthy();
	expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
});

it('an emptied number field is refused, not sent as 0', async () => {
	at('retention');
	render(Page);
	const audit = (await screen.findByLabelText('Audit log and drift events (days, 0 keeps all)')) as HTMLInputElement;
	await fireEvent.input(audit, { target: { value: '' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Check' }));
	expect(await screen.findByText('Enter a number.')).toBeTruthy();
	expect(calls.some((c) => c.method === 'PATCH')).toBe(false);
});

it('drift & deploy shows the leases timing fields and saves a changed debounce', async () => {
	at('drift-deploy');
	render(Page);
	const d = (await screen.findByLabelText('Leases debounce (milliseconds)')) as HTMLInputElement;
	expect(d.value).toBe('2000');
	expect(screen.getByLabelText('Leases safety-net interval (seconds)')).toBeTruthy();
	await fireEvent.input(d, { target: { value: '3000' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
	expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ leases_debounce_ms: 3000 });
});

it('DNS clean-up says where the lifecycle settings are, without a second way in', async () => {
	at('lifecycle-dns');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'DNS clean-up' })).toBeTruthy();
	expect(screen.getByText('Stale and delete thresholds are under Monitoring › Lifecycle.')).toBeTruthy();
	expect(document.querySelector('a[href="/monitoring/lifecycle"]')).toBeNull();
});

const previews = () => calls.filter((c) => c.path === '/v1/deployments/retention');
const patches = () => calls.filter((c) => c.method === 'PATCH');
const removing = (n: number) => () => Response.json({ would_remove: n, oldest: '2026-01-03T10:00:00Z', days: 30, keep: 10, max_months: 12, clock_behind: false });
async function saveRetention(label: string, value: string) {
	at('retention');
	render(Page);
	await fireEvent.input(await screen.findByLabelText(label), { target: { value } });
	await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
}
const days = 'Keep deployments (days, 0 = no normal rule)';

for (const [label, key, value, query] of [
	[days, 'deployment_days', 30, '?days=30&keep=10&max_months=12&automatic=true'],
	['Always keep before the current one (deployments)', 'deployment_keep', 3, '?days=90&keep=3&max_months=12&automatic=true'],
	['Hard limit (months, 0 = none)', 'deployment_max_months', 6, '?days=90&keep=10&max_months=6&automatic=true']
] as const) {
	it(`${key} is read in the preview with all three values, then saved`, async () => {
		await saveRetention(label, String(value));
		await waitFor(() => expect(patches().length).toBe(1));
		expect(previews().map((c) => c.search)).toEqual([query]);
		expect(patches()[0].body).toEqual({ [key]: value });
	});
}

it('the three deployment fields follow the audit log days', async () => {
	at('retention');
	render(Page);
	await screen.findByLabelText('Change history (days)');
	const labels = [...document.querySelectorAll('form .field label')].map((l) => l.textContent?.trim());
	expect(labels.slice(2, 6)).toEqual(['Audit log and drift events (days, 0 keeps all)', days, 'Always keep before the current one (deployments)', 'Hard limit (months, 0 = none)']);
});

it('rules that remove deployments ask with the count before saving', async () => {
	previewAnswer = removing(4);
	await saveRetention(days, '30');
	expect(await screen.findByText('Under these rules 4 deployments are due for removal, with their backup files. Saving removes nothing: they go at the next automatic clean-up, which also follows every deployment or restore, or sooner with Clean up now. Preserved copies stay.')).toBeTruthy();
	expect(patches()).toEqual([]);
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(patches().length).toBe(1));
	expect(patches()[0].body).toEqual({ deployment_days: 30 });
	expect(patches()[0].search).not.toContain('dry_run');
});

it('one deployment is asked about in the singular', async () => {
	previewAnswer = removing(1);
	await saveRetention(days, '30');
	expect(await screen.findByText('Under these rules 1 deployment is due for removal, with its backup files. Saving removes nothing: it goes at the next automatic clean-up, which also follows every deployment or restore, or sooner with Clean up now. Preserved copies stay.')).toBeTruthy();
});

it('Cancel on the count saves nothing', async () => {
	previewAnswer = removing(4);
	await saveRetention(days, '30');
	await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }));
	expect(screen.queryByRole('dialog')).toBeNull();
	expect(patches()).toEqual([]);
});

it('a preview that removes nothing saves without asking', async () => {
	await saveRetention(days, '30');
	expect(await screen.findByText('Saved.')).toBeTruthy();
	expect(previews().length).toBe(1);
	expect(screen.queryByRole('dialog')).toBeNull();
});

it('a failed preview shows its problem and saves nothing', async () => {
	previewAnswer = () => Response.json({ status: 500, title: 'PREVIEW-FAILED' }, { status: 500, headers: { 'Content-Type': 'application/problem+json' } });
	await saveRetention(days, '30');
	expect(await screen.findByText('PREVIEW-FAILED')).toBeTruthy();
	expect(patches()).toEqual([]);
});

it('a preview with no answer saves nothing', async () => {
	previewAnswer = () => {
		throw new TypeError('network');
	};
	await saveRetention(days, '30');
	expect(await screen.findByText(/No answer from the API/)).toBeTruthy();
	expect(patches()).toEqual([]);
});

it('a change of another retention field reads no preview', async () => {
	await saveRetention('Change history (days)', '10');
	await waitFor(() => expect(patches().length).toBe(1));
	expect(previews()).toEqual([]);
});

it('the save sends the ETag the preview was read under, not a later one', async () => {
	previewAnswer = removing(4);
	await saveRetention(days, '30');
	await screen.findByRole('dialog');
	mooring.update((m) => ({ ...m!, version: 9, etag: '"v9"' }));
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(patches().length).toBe(1));
	expect(patches()[0].ifMatch).toBe('"v3"');
});

it('a save without the question also sends the ETag of the preview', async () => {
	previewAnswer = () => {
		mooring.update((m) => ({ ...m!, etag: '"v9"' }));
		return Response.json({ would_remove: 0, days: 30, keep: 10, max_months: 12, clock_behind: false });
	};
	await saveRetention(days, '30');
	await waitFor(() => expect(patches().length).toBe(1));
	expect(patches()[0].ifMatch).toBe('"v3"');
});

const uncounted = "What these rules remove cannot be counted now: a deployment is recorded later than the server's clock. Saving removes nothing; they apply once the clock has passed it. Preserved copies stay.";
const behind = () => Response.json({ would_remove: 0, days: 30, keep: 10, max_months: 12, clock_behind: true });

it('with the clock behind, saving asks without a count', async () => {
	previewAnswer = behind;
	await saveRetention(days, '30');
	expect(await screen.findByText(uncounted)).toBeTruthy();
	expect(patches()).toEqual([]);
	await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(patches().length).toBe(1));
	expect(patches()[0].body).toEqual({ deployment_days: 30 });
});

it('Cancel with the clock behind saves nothing', async () => {
	previewAnswer = behind;
	await saveRetention(days, '30');
	await fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }));
	expect(patches()).toEqual([]);
});
