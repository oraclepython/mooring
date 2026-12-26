<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import FieldError from '../../../lib/components/FieldError.svelte';
	import Pager from '../../../lib/components/Pager.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { followed } from '../../../lib/follow.svelte';
	import { pagedList } from '../../../lib/paged.svelte';
	import { onLifecycle } from '../../../lib/stores/drift';
	import { actionError, counts, daysUntil, fmtDays, readRows, staleHint, stateOf, trackHost, untrackWatch, type LifecycleEffect, type LifecycleRow, type LifecycleSettings, type LifecycleState } from '../../../lib/stores/lifecycle';

	let form = $state<LifecycleSettings | null>(null);
	let etag = $state('');
	let effect = $state<LifecycleEffect | null>(null);
	let saveProblem = $state<Problem | null>(null);
	let settingsError = $state<Problem | null>(null);
	let saved = $state(false);
	let storedDelete = false;
	let confirmDelete = $state(false);
	let previewGen = 0;
	let timer: ReturnType<typeof setTimeout> | undefined;

	const list = pagedList<LifecycleRow>({ names: () => ['state', 'q'], load: readRows });
	const stateFilter = $derived(stateOf(list.query.filters.state));
	const search = followed(() => ({ q: list.query.filters.q ?? '' }));
	let target = $state<LifecycleRow | null>(null);
	let qTimer: ReturnType<typeof setTimeout> | undefined;

	const tabs: { value: LifecycleState | ''; label: string; key?: keyof NonNullable<typeof $counts> }[] = [
		{ value: '', label: 'All' },
		{ value: 'active', label: 'Active', key: 'active' },
		{ value: 'stale', label: 'Stale', key: 'stale' },
		{ value: 'not_tracked', label: 'Not tracked', key: 'not_tracked' },
		{ value: 'never_seen', label: 'Never seen', key: 'never_seen' }
	];
	const fieldPaths = ['tracking_new_reservations', 'stale_enabled', 'stale_after_days', 'delete_enabled', 'delete_after_days', 'dynamic_cleanup_enabled', 'dynamic_grace_minutes'];

	async function loadSettings() {
		try {
			const r = await api.GET('/v1/settings/lifecycle');
			if (r.data) {
				form = { ...r.data };
				storedDelete = r.data.delete_enabled;
				etag = r.response.headers.get('ETag') ?? '';
				settingsError = null;
			} else settingsError = problemOf(r.response, r.error);
		} catch {
			settingsError = { status: 0, title: 'The settings could not be read' };
		}
	}
	const body = () => {
		const f = form!;
		return { ...f, stale_after_days: Number(f.stale_after_days), delete_after_days: Number(f.delete_after_days), dynamic_grace_minutes: Number(f.dynamic_grace_minutes) };
	};
	async function preview() {
		if (!form) return;
		const my = ++previewGen;
		try {
			const r = await api.PATCH('/v1/settings/lifecycle', { params: { query: { dry_run: 'true' }, header: { 'If-Match': etag } }, body: body() });
			if (my !== previewGen) return;
			if (r.data) {
				effect = r.data.effect;
				saveProblem = null;
			} else {
				effect = null;
				saveProblem = problemOf(r.response, r.error);
			}
		} catch {
			if (my === previewGen) saveProblem = { status: 0, title: 'The preview failed; check the connection' };
		}
	}
	function changed() {
		saved = false;
		clearTimeout(timer);
		timer = setTimeout(() => void preview(), 300);
	}
	// Turning deletion on with reservations already eligible deletes them at once: ask first.
	function trySave() {
		if (form?.delete_enabled && !storedDelete && effect && effect.delete.length > 0) confirmDelete = true;
		else void save();
	}
	async function save() {
		if (!form) return;
		clearTimeout(timer);
		previewGen++;
		saved = false;
		try {
			const r = await api.PATCH('/v1/settings/lifecycle', { params: { header: { 'If-Match': etag } }, body: body() });
			if (r.data) {
				form = { ...r.data.settings };
				storedDelete = r.data.settings.delete_enabled;
				effect = r.data.effect;
				etag = r.response.headers.get('ETag') ?? etag;
				saveProblem = null;
				saved = true;
			} else saveProblem = problemOf(r.response, r.error);
		} catch {
			saveProblem = { status: 0, title: 'The save failed; check the connection' };
		}
	}
	const hasPath = (p: string) => !!saveProblem?.errors?.some((e) => e.path === p);
	const general = $derived(saveProblem && saveProblem.status !== 412 && !saveProblem.errors?.some((e) => e.path && fieldPaths.includes(e.path)) ? saveProblem : null);
	const names = (l: { name: string }[]) => l.map((x) => x.name).join(', ');

	function filter(state: LifecycleState | '', replace = false) {
		clearTimeout(qTimer);
		const q = search.inputs.q.trim();
		search.apply({ q });
		list.go({ state, q }, 0, list.query.limit, replace);
	}
	function searched() {
		clearTimeout(qTimer);
		qTimer = setTimeout(() => {
			if (search.inputs.q.trim() !== search.applied.q) filter(stateFilter, true);
		}, 250);
	}
	async function track(r: LifecycleRow) {
		if (await trackHost(r.id)) list.reload();
	}
	async function untrack() {
		const r = target;
		target = null;
		if (r?.watch_id && (await untrackWatch(r.watch_id))) list.reload();
	}
	const local = (t: string | null) => (t ? fmtTime(t, $mooring) : '');

	onMount(() => {
		void loadSettings();
		const off = onLifecycle(list.reload);
		return () => {
			off();
			clearTimeout(timer);
			clearTimeout(qTimer);
		};
	});
</script>

<h1>Lifecycle</h1>
<h2>Settings</h2>
<ProblemList problem={settingsError} />
{#if form}
	<form class="settings" onsubmit={(e) => { e.preventDefault(); trySave(); }} oninput={changed} onchange={changed}>
		<div><label><input type="checkbox" bind:checked={form.tracking_new_reservations} /> Track new reservations (last seen)</label><FieldError problem={hasPath('tracking_new_reservations') ? saveProblem : null} path="tracking_new_reservations" /></div>
		<div>
			<input type="checkbox" aria-label="Enable marking stale" bind:checked={form.stale_enabled} />
			<label for="stale-days">Mark stale after</label> <input id="stale-days" type="number" min="1" bind:value={form.stale_after_days} /> days without DHCPACK (DNS removed)
			<FieldError problem={hasPath('stale_after_days') ? saveProblem : null} path="stale_after_days" />
		</div>
		<div>
			<input type="checkbox" aria-label="Enable deletion" bind:checked={form.delete_enabled} />
			<label for="delete-days">Delete after</label> <input id="delete-days" type="number" min="1" bind:value={form.delete_after_days} /> days without DHCPACK
			<FieldError problem={hasPath('delete_after_days') ? saveProblem : null} path="delete_after_days" />
		</div>
		<div>
			<input type="checkbox" aria-label="Enable dynamic clean-up" bind:checked={form.dynamic_cleanup_enabled} />
			<label for="grace">Remove dynamic leftovers</label> <input id="grace" type="number" min="0" bind:value={form.dynamic_grace_minutes} /> minutes after the lease ended
			<FieldError problem={hasPath('dynamic_grace_minutes') ? saveProblem : null} path="dynamic_grace_minutes" />
		</div>
		{#if effect}
			<span class="preview" title={`Become stale: ${names(effect.stale)}\nEligible for deletion: ${names(effect.delete)}`}>Preview: {effect.stale.length} become stale now, {effect.delete.length} eligible for deletion</span>
		{/if}
		<button type="submit" class="primary">Save</button>
		{#if saved}<span class="ok-line" role="status">Saved</span>{/if}
		{#if saveProblem?.status === 412}<div class="error" role="alert">Settings changed elsewhere — reload</div><button type="button" onclick={() => { saveProblem = null; void loadSettings(); }}>Reload</button>{/if}
		<ProblemList problem={general} />
	</form>
{/if}

<h2>Reservations</h2>
<div role="tablist" class="tabs">
	{#each tabs as t}
		<button type="button" role="tab" aria-selected={stateFilter === t.value} onclick={() => filter(t.value)}>{t.label}{#if t.key && $counts} ({$counts[t.key]}){/if}</button>
	{/each}
</div>
<input type="search" placeholder="Search name, IP or MAC" bind:value={search.inputs.q} oninput={searched} />
<ProblemList problem={list.problem} />
<ProblemList problem={$actionError} />
<table>
	<thead><tr><th>Name</th><th>IP</th><th>Last seen</th><th>State</th><th>Deleted in</th><th></th></tr></thead>
	<tbody>
		{#each list.rows as r (r.id)}
			{@const d = daysUntil(r.delete_at)}
			<tr>
				<td><a href={`/network/reservations/${r.id}/general`}>{r.name}</a></td>
				<td>{r.ips.join(', ')}</td>
				<td>{local(r.last_seen) || 'never'}</td>
				<td>{r.state}{#if r.state === 'stale'}<div class="muted hint">{staleHint}</div>{/if}</td>
				<td>{d === null ? '—' : fmtDays(d)}</td>
				<td>
					{#if r.tracked}<button onclick={() => (target = r)}>Untrack</button>{:else}<button onclick={() => void track(r)}>Track</button>{/if}
				</td>
			</tr>
		{/each}
	</tbody>
</table>
<Pager total={list.total} offset={list.query.offset} limit={list.query.limit} onpage={list.page} onsize={list.size} />
{#if confirmDelete && effect}
	<Confirm message={`Delete ${effect.delete.length} reservation(s) now? They are removed by an automatic deployment.`} confirmLabel="Yes, delete" onconfirm={() => { confirmDelete = false; void save(); }} oncancel={() => (confirmDelete = false)} />
{/if}
{#if target}
	<Confirm message={`Untrack ${target.name}? Its last-seen date is cleared.`} confirmLabel="Yes, untrack" onconfirm={() => void untrack()} oncancel={() => (target = null)} />
{/if}
