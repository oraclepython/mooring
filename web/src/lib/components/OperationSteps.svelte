<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import type { Step } from '../stores/operations';

	let { steps, firstAck = false }: { steps: Step[]; firstAck?: boolean } = $props();
	const mark = (s: string) => (s === 'ok' ? '✓' : s === 'failed' ? '✗' : '…');
</script>

<ol class="op-steps" aria-label="Steps">
	{#each steps as s (s.step)}
		<li class={s.state}>
			<span class="mark" aria-label={s.state}>{mark(s.state)}</span>
			{s.step}
			{#if s.step === 'first-ack' && s.state === 'start'}<em>waiting for the first DHCPACK</em>{/if}
			<time>{fmtTime(s.at, $mooring)}</time>
		</li>
	{/each}
	{#if firstAck && !steps.some((s) => s.step === 'first-ack')}
		<li class="start"><span class="mark">…</span> first-ack <em>waiting for the first DHCPACK</em></li>
	{/if}
</ol>

<style>
	.op-steps { list-style: none; padding: 0; margin: 0.5rem 0; }
	.failed { color: var(--error); }
	.ok .mark { color: var(--ok-text); }
	time { margin-left: 0.5rem; opacity: 0.7; font-size: 0.85em; }
</style>
