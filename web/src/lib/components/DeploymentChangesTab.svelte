<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import type { components } from '../api/schema';
	import { folded, ordered } from '../confdiff';
	import ConfView from './ConfView.svelte';
	import ReadNotes from './ReadNotes.svelte';
	import ReadRefusal from './ReadRefusal.svelte';

	// after: a finished restore, which makes the tab read again.
	let { id, status, after }: { id: string; status: string; after: unknown } = $props();
	let diff = $state<components['schemas']['DeploymentDiff'] | null>(null);
	let problem = $state<Problem | null>(null);

	// Both switches live in the address; the defaults are left out.
	const against = $derived(page.url.searchParams.get('against') === 'live' ? 'live' : 'before');
	const whole = $derived(page.url.searchParams.get('show') === 'all');
	function set(name: string, value: string) {
		const url = new URL(page.url.href);
		if (value) url.searchParams.set(name, value);
		else url.searchParams.delete(name);
		void goto(url.pathname + url.search, { replace: true, reset: false });
	}

	// Only the latest read applies. "Show" is not read here, so it asks nothing.
	let seq = 0;
	$effect(() => {
		const i = id;
		const a = against;
		void after;
		const mine = ++seq;
		diff = null;
		problem = null;
		void answered(api.GET('/v1/deployments/{id}/diff', { params: { path: { id: i }, query: { against: a } } }), noRead).then(
			({ data, response, error }) => {
				if (mine !== seq) return;
				if (data) diff = data;
				else problem = problemOf(response, error);
			}
		);
	});

	const lines = $derived.by(() => {
		if (!diff) return [];
		const all = ordered(diff.lines);
		return whole ? all : folded(all);
	});
	const same = $derived(!!diff && !diff.added && !diff.removed);
</script>

<div class="switches">
	<fieldset>
		<legend>Compare</legend>
		<label><input type="radio" name="against" checked={against === 'before'} onchange={() => set('against', '')} /> What this deployment changed</label>
		<label><input type="radio" name="against" checked={against === 'live'} onchange={() => set('against', 'live')} /> What restoring it would change</label>
	</fieldset>
	<fieldset>
		<legend>Show</legend>
		<label><input type="radio" name="show" checked={!whole} onchange={() => set('show', '')} /> Only the changes</label>
		<label><input type="radio" name="show" checked={whole} onchange={() => set('show', 'all')} /> Whole file, changes highlighted</label>
	</fieldset>
</div>
<p class="muted">
	{against === 'live'
		? 'From dhcpd.conf on the server now to the file of this deployment: green comes back, red goes.'
		: 'From the file just before this deployment to the one it installed.'}
</p>
<ReadNotes {status} exact={diff?.exact} secretChanged={diff?.secret_changed} />
{#if problem}
	<ReadRefusal {problem} />
{:else if diff}
	<p>{same ? 'No difference.' : `${diff.added} added, ${diff.removed} removed`}</p>
	{#if !same || whole}
		<ConfView {lines} diff label="Changes in dhcpd.conf" />
	{/if}
{/if}

<style>
	.switches { display: flex; flex-wrap: wrap; gap: 8px 16px; }
	fieldset { display: flex; flex-wrap: wrap; gap: 4px 14px; min-width: 0; margin: 0; padding: 4px 10px 8px; border: 1px solid var(--border); border-radius: 6px; }
	.muted { color: var(--muted); }
</style>
