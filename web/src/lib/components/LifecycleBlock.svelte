<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import Confirm from './Confirm.svelte';
	import ProblemList from './ProblemList.svelte';
	import { actionError, daysUntil, fmtDays, staleHint, trackHost, untrackWatch, type LifecycleStatus } from '../stores/lifecycle';

	let { hostId, name, status, onchange }: { hostId: string; name: string; status: LifecycleStatus; onchange: () => void } = $props();
	let confirming = $state(false);
	const local = (t: string | null) => (t ? fmtTime(t, $mooring) : '');
	const deletedIn = $derived(daysUntil(status.delete_at));

	async function track() {
		if (await trackHost(hostId)) onchange();
	}
	async function untrack() {
		confirming = false;
		if (status.watch_id && (await untrackWatch(status.watch_id))) onchange();
	}
</script>

<section class="lifecycle">
	<h2>Lifecycle</h2>
	<dl>
		<dt>State</dt><dd>{status.state}</dd>
		<dt>Last seen</dt><dd>{local(status.last_seen) || 'never'}</dd>
		<dt>Stale at</dt><dd>{local(status.stale_at) || '—'}</dd>
		<dt>Deleted in</dt><dd>{deletedIn === null ? '—' : fmtDays(deletedIn)}</dd>
	</dl>
	{#if status.state === 'stale'}<p class="muted hint">{staleHint}</p>{/if}
	{#if status.tracked}
		<button type="button" onclick={() => (confirming = true)}>Untrack</button>
	{:else}
		<button type="button" onclick={track}>Track</button>
	{/if}
	<ProblemList problem={$actionError} />
</section>
{#if confirming}
	<Confirm message={`Untrack ${name}? Its last-seen date is cleared.`} confirmLabel="Yes, untrack" onconfirm={untrack} oncancel={() => (confirming = false)} />
{/if}
