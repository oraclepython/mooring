<script lang="ts">
	import Confirm from '../../../../lib/components/Confirm.svelte';
	import FieldError from '../../../../lib/components/FieldError.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import Tabs from '../../../../lib/components/Tabs.svelte';
	import DataTable from '../../../../lib/components/DataTable.svelte';
	import { api, noRead, problemOf, type Problem } from '../../../../lib/api/client';
	import { loadMooring, mooring, saveMooring, type MooringPatch, type MooringSettings } from '../../../../lib/stores/mooring';
	import { page } from '$app/state';

	type Kind = 'bool' | 'number' | 'select';
	type Field = { key: keyof MooringSettings; label: string; kind: Kind; help?: string; options?: { value: string | number; label: string }[]; disabledWhen?: keyof MooringSettings };
	const sizes = [10, 25, 50, 100, 200].map((n) => ({ value: n, label: String(n) }));
	const SECTIONS: { id: string; label: string; fields: Field[] }[] = [
		{ id: 'interface', label: 'Interface', fields: [
			{ key: 'impact_notes', label: 'Impact notes', kind: 'bool', help: 'Show on DHCP config › Global settings what each setting does to this configuration.' },
			{ key: 'page_size', label: 'Default page size', kind: 'select', options: sizes },
			{ key: 'time_display', label: 'Time display', kind: 'select', options: [{ value: 'local', label: 'Local time' }, { value: 'utc', label: 'UTC' }] }
		] },
		{ id: 'sessions', label: 'Sessions', fields: [
			{ key: 'session_idle_minutes', label: 'Idle timeout (minutes)', kind: 'number' },
			{ key: 'session_max_hours', label: 'Maximum session length (hours)', kind: 'number' }
		] },
		{ id: 'drift-deploy', label: 'Drift & deploy', fields: [
			{ key: 'drift_safety_poll', label: 'Drift safety-net check', kind: 'bool' },
			{ key: 'drift_safety_poll_seconds', label: 'Safety-net interval (seconds)', kind: 'number', disabledWhen: 'drift_safety_poll' },
			{ key: 'restart_wait_seconds', label: 'Wait for dhcpd to start (seconds)', kind: 'number' },
			{ key: 'leases_stale_minutes', label: 'Leases view stale after (minutes)', kind: 'number' },
			{ key: 'leases_debounce_ms', label: 'Leases debounce (milliseconds)', kind: 'number' },
			{ key: 'leases_safety_net_seconds', label: 'Leases safety-net interval (seconds)', kind: 'number', help: 'The leases service picks these up at its next report.' }
		] },
		{ id: 'lifecycle-dns', label: 'DNS clean-up', fields: [
			{ key: 'dns_writes', label: 'DNS writes', kind: 'bool' },
			{ key: 'dns_sweep_hours', label: 'DNS safety-net sweep (hours)', kind: 'number' }
		] },
		{ id: 'retention', label: 'Retention', fields: [
			{ key: 'history_days', label: 'Change history (days)', kind: 'number' },
			{ key: 'lease_history_days', label: 'Lease history (days, 0 keeps all)', kind: 'number' },
			{ key: 'audit_retention_days', label: 'Audit log and drift events (days, 0 keeps all)', kind: 'number' },
			{ key: 'deployment_days', label: 'Keep deployments (days, 0 = no normal rule)', kind: 'number' },
			{ key: 'deployment_keep', label: 'Always keep before the current one (deployments)', kind: 'number' },
			{ key: 'deployment_max_months', label: 'Hard limit (months, 0 = none)', kind: 'number' },
			{ key: 'audit_prune_hours', label: 'Audit clean-up interval (hours)', kind: 'number' }
		] },
		{ id: 'host', label: 'Host-managed', fields: [] }
	];
	const tabItems = SECTIONS.map((s) => ({ label: s.label, href: `/settings/mooring/${s.id}` }));
	const chip = { default: 'default', environment: 'from environment', saved: 'saved' } as const;

	const section = $derived(SECTIONS.find((s) => s.id === page.params.section) ?? SECTIONS[0]);
	let form = $state<Record<string, unknown>>({});
	let loadedFor = '';
	let problem = $state<Problem | null>(null);
	let warnings = $state<string[] | null>(null);
	let note = $state('');
	let confirm = $state(false);
	let checking = $state(false); // the preview of new retention rules is read
	// what is due under the rules (behind: it cannot be counted), waiting for Save
	let due = $state<{ count: number; behind: boolean; body: MooringPatch; etag: string } | null>(null);
	let hostRows = $state<{ name: string; value: string; env: string }[]>([]);
	let hostProblem = $state<Problem | null>(null);

	// Reset the form from the store when the section opens or the stored version changes.
	$effect(() => {
		const m = $mooring;
		const key = section.id + ':' + (m?.version ?? '');
		if (!m || key === loadedFor) return;
		loadedFor = key;
		form = Object.fromEntries(section.fields.map((f) => [f.key, m.settings[f.key]]));
		problem = null;
		warnings = null;
	});
	$effect(() => {
		if (!$mooring) void loadMooring();
	});
	$effect(() => {
		if (section.id !== 'host') return;
		void (async () => {
			try {
				const r = await api.GET('/v1/settings/host');
				if (r.data) {
					hostRows = r.data.items.map((i) => ({ name: i.name, env: i.env, value: Array.isArray(i.value) ? i.value.join(', ') : i.value === null || i.value === undefined ? '—' : String(i.value) }));
					hostProblem = null;
				} else hostProblem = problemOf(r.response, r.error);
			} catch {
				hostProblem = { status: 0, title: 'The host values could not be read' };
			}
		})();
	});

	const patch = (): MooringPatch => {
		const m = $mooring!;
		const out: Record<string, unknown> = {};
		for (const f of section.fields) {
			let v = form[f.key];
			if (f.kind === 'number' || (f.kind === 'select' && typeof m.settings[f.key] === 'number')) v = Number(v);
			if (v !== m.settings[f.key]) out[f.key] = v;
		}
		return out as MooringPatch;
	};
	const hasPath = (p: string) => !!problem?.errors?.some((e) => e.path === p);
	const general = $derived(problem && problem.status !== 412 && !problem.errors?.some((e) => e.path && section.fields.some((f) => f.key === e.path)) ? problem : null);

	const emptyFields = () => section.fields.filter((f) => f.kind === 'number' && (form[f.key] === null || form[f.key] === undefined || form[f.key] === '' || Number.isNaN(Number(form[f.key]))));

	/** run checks or saves body: the form's changes, or the ones a preview was read for, with the ETag of then. */
	async function run(dry: boolean, body?: MooringPatch, etag?: string) {
		const m = $mooring;
		if (!m) return;
		note = '';
		// An emptied number field would be sent as 0 (for retention: keep all).
		const empty = emptyFields();
		if (empty.length) {
			warnings = null;
			problem = { status: 422, title: 'Some values are missing', errors: empty.map((f) => ({ path: f.key, code: 'invalid_setting', message: 'Enter a number.' })) };
			return;
		}
		body ??= patch();
		if (Object.keys(body).length === 0) {
			problem = null;
			warnings = null;
			note = 'Nothing changed.';
			return;
		}
		const r = await saveMooring(body, dry, etag ?? m.etag);
		if (r.ok) {
			problem = null;
			warnings = r.data.warnings ?? [];
			if (!dry) {
				loadedFor = '';
				note = 'Saved.';
			} else note = 'Checked, nothing stored.';
		} else if (r.problem.status === 412) {
			problem = null;
			warnings = null;
			loadedFor = '';
			await loadMooring();
			note = 'Settings changed elsewhere; reloaded.';
		} else {
			problem = r.problem;
			warnings = null;
		}
	}
	function trySave() {
		const body = patch();
		if (body.dns_writes === true) confirm = true;
		else if (!emptyFields().length && ('deployment_days' in body || 'deployment_keep' in body || 'deployment_max_months' in body)) void preview(body);
		else void run(false);
	}
	/** preview saves body, asking first when deployments are due under its retention rules. */
	async function preview(body: MooringPatch) {
		if (checking || !$mooring) return;
		const etag = $mooring.etag; // the save is of what was previewed
		checking = true;
		note = '';
		const query = { days: Number(form.deployment_days), keep: Number(form.deployment_keep), max_months: Number(form.deployment_max_months), automatic: true };
		let answer: { would_remove: number; clock_behind: boolean } | null = null;
		try {
			const { data, response, error } = await api.GET('/v1/deployments/retention', { params: { query } });
			if (data) answer = data;
			else problem = problemOf(response, error);
		} catch {
			problem = noRead;
		}
		checking = false;
		if (!answer) warnings = null;
		else if (answer.clock_behind || answer.would_remove > 0) due = { count: answer.would_remove, behind: answer.clock_behind, body, etag };
		else await run(false, body, etag);
	}
	const idOf = (k: string) => 'mf-' + k;
</script>

<h1>Settings › Mooring</h1>
<Tabs label="Sections" items={tabItems} active={`/settings/mooring/${section.id}`} />

{#if section.id === 'host'}
	<p>These values are set on the host (compose.yml / .env) and need a restart to change.</p>
	<ProblemList problem={hostProblem} />
	<DataTable columns={[{ key: 'name', label: 'Name' }, { key: 'value', label: 'Value', mono: true }, { key: 'env', label: 'Set by', mono: true }]} rows={hostRows} empty="No values." />
{:else if $mooring}
	<h2>{section.label}</h2>
	<form class="settings" onsubmit={(e) => { e.preventDefault(); trySave(); }}>
		{#each section.fields as f (f.key)}
			<div class="field">
				{#if f.kind === 'bool'}
					<label><input type="checkbox" id={idOf(f.key)} bind:checked={form[f.key] as boolean} /> {f.label}</label>
				{:else if f.kind === 'select'}
					<label for={idOf(f.key)}>{f.label}</label>
					<select id={idOf(f.key)} bind:value={form[f.key]}>
						{#each f.options ?? [] as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
					</select>
				{:else}
					<label for={idOf(f.key)}>{f.label}</label>
					<input id={idOf(f.key)} type="number" min="0" bind:value={form[f.key]} disabled={f.disabledWhen ? !form[f.disabledWhen] : false} />
				{/if}
				<span class="chip">{chip[$mooring.origin[f.key]]}</span>
				{#if f.help}<div class="help">{f.help}</div>{/if}
				<FieldError problem={hasPath(f.key) ? problem : null} path={f.key} />
			</div>
		{/each}
		{#if section.id === 'lifecycle-dns'}<p class="help">Stale and delete thresholds are under Monitoring › Lifecycle.</p>{/if}
		<ProblemList problem={general} />
		<div class="buttons foot">
			<button type="button" onclick={() => void run(true)}>Check</button>
			<button type="submit" class="primary" disabled={checking}>Save</button>
		</div>
	</form>
	{#if note}<p role="status">{note}</p>{/if}
	{#if warnings && warnings.length}
		<section class="answer" role="status">
			<ul>{#each warnings as w}<li>{w}</li>{/each}</ul>
		</section>
	{/if}
{/if}

{#if confirm}
	<Confirm
		message="Turn on DNS writes? Mooring will add and remove records in the zones it manages."
		onconfirm={() => { confirm = false; void run(false); }}
		oncancel={() => (confirm = false)}
	/>
{/if}
{#if due}
	<Confirm
		message={`${due.behind ? "What these rules remove cannot be counted now: a deployment is recorded later than the server's clock. Saving removes nothing; they apply once the clock has passed it." : `Under these rules ${due.count === 1 ? '1 deployment is due for removal, with its' : `${due.count} deployments are due for removal, with their`} backup files. Saving removes nothing: ${due.count === 1 ? 'it goes' : 'they go'} at the next automatic clean-up, which also follows every deployment or restore, or sooner with Clean up now.`} Preserved copies stay.`}
		confirmLabel="Save"
		onconfirm={() => { const d = due; due = null; void run(false, d?.body, d?.etag); }}
		oncancel={() => (due = null)}
	/>
{/if}

<style>
	.field { margin: 8px 0; }
	.chip { font-size: 11px; background: var(--code-bg); border-radius: 9px; padding: 1px 8px; margin-left: 6px; }
	.help { font-size: 12px; color: var(--muted); }
	.foot { margin-top: 12px; }
</style>
