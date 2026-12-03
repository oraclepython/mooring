<script lang="ts">
	import type { StepState } from '../stepedit';
	let { st }: { st: StepState } = $props();
</script>

{#if st.kind === 'edit'}
	<p class="banner" role="status">Editing batch step {st.step.n + 1}</p>
{:else if st.kind === 'stale'}
	<p class="note" role="status">That batch step no longer matches this page</p>
{/if}

<style>
	.banner { background: var(--warn-bg); color: var(--warn-text); padding: 4px 8px; }
	.note { color: var(--muted); }
</style>
