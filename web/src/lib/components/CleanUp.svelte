<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { operation } from '../stores/operations';
	import { fmtTime } from '../time';
	import { api, noRead, problemOf, type Problem } from '../api/client';
	import type { components } from '../api/schema';
	import Confirm from './Confirm.svelte';
	import ProblemList from './ProblemList.svelte';

	type Result = components['schemas']['DeploymentCleanup'];
	/** oncleaned tells the page that deployments may be gone. */
	let { oncleaned }: { oncleaned?: () => void } = $props();

	let rules = $state<{ days: number; keep: number; max_months: number } | null>(null);
	let problem = $state<Problem | null>(null);
	let asking = $state<{ count: number; oldest: string } | null>(null);
	let busy = $state(false); // from the click to the answer
	let nothing = $state(false);
	let behind = $state(false); // the clock is behind a recorded deployment
	const operating = $derived(!!$operation && !$operation.result);
	let result = $state<Result | null>(null);

	const count = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`;
	const line = $derived.by(() => {
		if (!rules) return '';
		const { days, keep, max_months } = rules;
		const out: string[] = [];
		const kept = `the current one${keep > 0 ? ` and the ${keep} before it` : ''}`;
		if (days > 0) out.push(`Deployments older than ${count(days, 'day')} are removed; ${kept} ${keep > 0 ? 'stay' : 'stays'}.`);
		if (max_months > 0) out.push(`After ${count(max_months, 'month')} Clean up now removes all; automatic clean-ups still keep ${kept}.`);
		return out.join(' ') || 'No retention rule is set.';
	});

	/** read gets the preview of the saved rules; null when it failed. */
	async function read() {
		try {
			const { data, response, error } = await api.GET('/v1/deployments/retention');
			problem = problemOf(response, error);
			if (!data) return null;
			rules = data;
			return data;
		} catch {
			problem = noRead;
			return null;
		}
	}
	$effect(() => {
		void read();
	});

	async function start() {
		if (busy) return;
		busy = true;
		nothing = false;
		behind = false;
		result = null;
		const p = await read();
		if (p && p.would_remove > 0) {
			asking = { count: p.would_remove, oldest: p.oldest ?? '' };
			return;
		}
		behind = !!p?.clock_behind;
		nothing = !!p && !behind;
		busy = false;
	}
	function cancel() {
		asking = null;
		busy = false;
	}
	async function clean() {
		if (!asking) return;
		asking = null;
		try {
			const { data, response, error } = await api.POST('/v1/deployments/cleanup');
			if (data?.clock_behind) behind = true;
			else if (data) result = data;
			else problem = problemOf(response, error);
		} catch {
			problem = { status: 0, title: 'No answer from the API. The clean-up may have run; the list shows what is left.' };
		}
		busy = false;
		oncleaned?.();
	}
</script>

<section class="cleanup">
	{#if rules}<p class="rules">{line} <a href="/settings/mooring/retention">Change</a></p>{/if}
	<button type="button" disabled={busy || operating} onclick={start}>Clean up now</button>
	{#if nothing}<p role="status">Nothing to clean up.</p>{/if}
	{#if behind}<p role="status">Nothing is removed for now: a deployment is recorded later than the server's clock.</p>{/if}
	{#if result}
		<p role="status">Removed {result.removed}.</p>
		{#each result.failed as f (f.id)}
			<p class="warn">{f.id}: {f.reason}; it stays and is tried again.</p>
		{/each}
	{/if}
	<ProblemList {problem} />
</section>

{#if asking}
	<Confirm
		message={`Remove ${count(asking.count, 'deployment')} and ${asking.count === 1 ? 'its' : 'their'} backup files? The oldest is from ${fmtTime(asking.oldest, $mooring)}. This cannot be undone. Preserved copies stay.`}
		confirmLabel="Clean up"
		onconfirm={clean}
		oncancel={cancel}
	/>
{/if}

<style>
	.cleanup { margin-bottom: 24px; }
	.rules { color: var(--muted); }
	.warn { color: var(--warn-text); background: var(--warn-bg); border-radius: 6px; padding: 0 4px; overflow-wrap: anywhere; }
</style>
