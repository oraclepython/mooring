<script lang="ts">
	import { goto } from '$app/navigation';
	import { draft } from '../stores/draft';
	import { dhcpdLoad, drift } from '../stores/drift';
	import RestartDhcpd from './RestartDhcpd.svelte';
	const hhmm = (t: string) => new Date(t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
	const words: Record<string, string> = {
		'dhcpd-died': 'dhcpd died',
		'dhcpd-config-error': 'dhcpd refused its configuration',
		'not-running': 'dhcpd is not running',
		unknown: 'its state cannot be read'
	};
	// deploying and drift have their own bands; events-unavailable is shown below.
	const gateReason = $derived($dhcpdLoad?.gate && !$dhcpdLoad.gate.open ? $dhcpdLoad.gate.reason : '');
	const notReady = $derived(gateReason !== '' && !['deploying', 'drift', 'events-unavailable'].includes(gateReason));
</script>

{#if $drift?.kind === 'drift'}
	<div class="driftband" role="alert">
		<span>dhcpd.conf changed on ns10 at {hhmm($drift.detected_at)}, not by Mooring</span>
		<a href="/drift">Diff</a>
		<a href="/drift">Reconcile</a>
		{#each $drift.draft_overlap ?? [] as o}
			<p class="overlap">Your draft overlaps this hand edit: {o.reason}. Discard the draft or edit dhcpd.conf back. <a href="/draft/diff">Draft</a></p>
		{/each}
	</div>
{:else if $drift?.kind === 'unparseable'}
	<div class="driftband" role="alert">
		<span>dhcpd.conf does not parse: {$drift.parse_error || $drift.summary}</span>
		<a href="/drift">Diff</a>
	</div>
{/if}
{#if gateReason === 'events-unavailable'}
	<div class="driftband events" role="alert">
		<span>Mooring cannot see dhcpd's events (helper events socket); the gate is closed.</span>
	</div>
{/if}
{#if notReady}
	<div class="driftband dhcpd gate" role="alert">
		<span>dhcpd is not ready: {words[gateReason] ?? gateReason}.</span>
		<RestartDhcpd />
	</div>
{:else if $dhcpdLoad?.state === 'stale'}
	<div class="driftband dhcpd" role="alert">
		<span>dhcpd has not been restarted since dhcpd.conf changed ({new Date($dhcpdLoad.file_changed_at).toLocaleString()}); it still serves the previous file. Restart isc-dhcpd to load it.</span>
		<RestartDhcpd />
	</div>
{:else if $dhcpdLoad?.state === 'not_running'}
	<div class="driftband dhcpd" role="alert">
		<span>dhcpd (isc-dhcpd) is not running.</span>
		<RestartDhcpd />
	</div>
{/if}
<div class="draftbar">
	<span>
		{#if $draft.changes === 0}No changes{:else}Draft: {$draft.changes} {$draft.changes === 1 ? 'change' : 'changes'} · {$draft.warnings} {$draft.warnings === 1 ? 'warning' : 'warnings'}{/if}
	</span>
	<button onclick={() => goto('/draft/diff')}>Diff</button>
	<button disabled={$draft.changes === 0} onclick={() => goto('/draft/test')}>Test</button>
	<button class="deploy" disabled={$draft.changes === 0} onclick={() => goto('/deploy')}>Deploy</button>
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
