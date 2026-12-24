<script lang="ts">
	import type { Problem } from '../api/client';
	import ProblemList from './ProblemList.svelte';

	// Why the file or the difference of a deployment is not there.
	let { problem }: { problem: Problem } = $props();
</script>

{#if problem.status === 404 && problem.errors?.[0]?.code !== 'no_live_file'}
	<p>Removed by retention, or never existed.</p>
{:else if problem.errors?.[0]?.code === 'no_backup'}
	<p class="muted">{problem.errors[0].message}</p>
{:else}
	<ProblemList {problem} />
{/if}

<style>
	.muted { color: var(--muted); }
</style>
