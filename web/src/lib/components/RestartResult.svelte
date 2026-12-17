<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { lastRestart } from '../stores/drift';
	import ProblemList from './ProblemList.svelte';
</script>

{#if $lastRestart}
	<div class="restart-result">
		{#if $lastRestart.kind === 'loaded'}
			<p class="ok-line" role="status">dhcpd restarted and loaded the config.</p>
		{:else if $lastRestart.kind === 'not_ready'}
			<div class="problems" role="alert">
				<p>dhcpd did not come back:</p>
				{#if $lastRestart.restarted_at}<p>Restarted at {fmtTime($lastRestart.restarted_at, $mooring)}.</p>{/if}
				<ul class="mono">
					{#each $lastRestart.problems as line}<li>{line}</li>{/each}
				</ul>
			</div>
		{:else}
			<ProblemList problem={$lastRestart.problem} />
		{/if}
		<button onclick={() => lastRestart.set(null)}>Dismiss</button>
	</div>
{/if}

<style>
	.ok-line { color: var(--ok-text); }
	.mono { font-family: ui-monospace, monospace; }
</style>
