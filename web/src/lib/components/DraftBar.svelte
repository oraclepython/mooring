<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtClock, fmtTime } from '../time';
	import { goto } from '$app/navigation';
	import { waiting } from '../stores/changesets';
	import { draft } from '../stores/draft';
	import { dhcpdLoad, drift, gateWords, live, reconnect } from '../stores/drift';
	import { ddns, dismissDdns } from '../stores/events';
	import RestartDhcpd from './RestartDhcpd.svelte';
	import RestartResult from './RestartResult.svelte';
	const hhmm = (t: string) => fmtClock(t, $mooring);
	// deploying, restarting and drift have their own bands; events-unavailable is shown below.
	const gateReason = $derived($dhcpdLoad?.gate && !$dhcpdLoad.gate.open ? $dhcpdLoad.gate.reason : '');
	const notReady = $derived(gateReason !== '' && !['deploying', 'restarting', 'drift', 'events-unavailable'].includes(gateReason));
</script>

{#if $live === 'retrying'}
	<div class="driftband live" role="status"><span>Live updates are interrupted; reconnecting. What you see may be out of date.</span></div>
{:else if $live === 'stopped'}
	<div class="driftband live" role="alert">
		<span>Live updates stopped; this page does not follow changes any more.</span>
		<button onclick={reconnect}>Reconnect</button>
	</div>
{/if}
{#if $drift?.kind === 'drift'}
	<div class="driftband" role="alert">
		<span>dhcpd.conf changed on ns10 at {hhmm($drift.detected_at)}, not by Mooring</span>
		<a href="/operations/drift">Diff</a>
		<a href="/operations/drift">Reconcile</a>
		{#each $drift.draft_overlap ?? [] as o}
			<p class="overlap">Your draft overlaps this hand edit: {o.reason}. Discard the draft or edit dhcpd.conf back. <a href="/operations/draft/diff">Draft</a></p>
		{/each}
	</div>
{:else if $drift?.kind === 'unparseable'}
	<div class="driftband" role="alert">
		<span>dhcpd.conf does not parse: {$drift.parse_error || $drift.summary}</span>
		<a href="/operations/drift">Diff</a>
	</div>
{/if}
{#if $waiting.total > 0}
	<div class="driftband" role="alert">
		{#if $waiting.total === 1}
			<span>{$waiting.kind === 'deployment' ? 'A deployment waits for your answer' : 'A change set needs your answer'}</span>
			<a href={`/operations/activity/${encodeURIComponent($waiting.id)}`}>Answer</a>
		{:else}
			<span>{$waiting.total} operations wait for your answer</span>
			<a href="/operations/activity?status=needs_attention">Answer</a>
		{/if}
	</div>
{/if}
{#if gateReason === 'events-unavailable'}
	<div class="driftband events" role="alert">
		<span>Mooring cannot see dhcpd's events (helper events socket); the gate is closed.</span>
	</div>
{/if}
{#if notReady}
	<div class="driftband dhcpd gate" role="alert">
		<span>dhcpd is not ready: {gateWords[gateReason] ?? gateReason}.</span>
		{#if $dhcpdLoad?.state !== 'stale' && $dhcpdLoad?.state !== 'not_running'}<RestartDhcpd />{/if}
	</div>
{/if}
{#if $dhcpdLoad?.state === 'stale'}
	<div class="driftband dhcpd" role="alert">
		<span>dhcpd has not been restarted since dhcpd.conf changed ({fmtTime($dhcpdLoad.file_changed_at, $mooring)}); it still serves the previous file. Restart isc-dhcpd to load it.</span>
		<RestartDhcpd />
	</div>
{:else if $dhcpdLoad?.state === 'not_running'}
	<div class="driftband dhcpd" role="alert">
		<span>dhcpd (isc-dhcpd) is not running.</span>
		<RestartDhcpd />
	</div>
{/if}
{#if $ddns}
	<div class="driftband ddns" role="alert">
		<span>DNS update failed for {$ddns.latest.name || $ddns.latest.ip} at {hhmm($ddns.latest.time)} ({$ddns.count} {$ddns.count === 1 ? 'failure' : 'failures'})</span>
		<a href="/monitoring/events">Events</a>
		<button onclick={dismissDdns}>Dismiss</button>
	</div>
{/if}
<RestartResult />
<div class="draftbar">
	<span>
		{#if $draft.changes === 0}No changes{:else}Draft: {$draft.changes} {$draft.changes === 1 ? 'change' : 'changes'} · {$draft.warnings} {$draft.warnings === 1 ? 'warning' : 'warnings'}{/if}
	</span>
	<button onclick={() => goto('/operations/draft/diff')}>Diff</button>
	<button disabled={$draft.changes === 0} onclick={() => goto('/operations/draft/test')}>Test</button>
	<button class="deploy" disabled={$draft.changes === 0} onclick={() => goto('/operations/deploy')}>Deploy</button>
</div>

<style>
	.driftband {
		background: var(--error);
		color: var(--on-primary);
		padding: 6px 12px;
		display: flex;
		gap: 12px;
		align-items: center;
		flex-wrap: wrap;
	}
	.driftband .overlap {
		margin: 0;
		flex-basis: 100%;
	}
	.driftband a {
		color: var(--on-primary);
		text-decoration: underline;
	}
</style>
