<script lang="ts">
	import { onMount } from 'svelte';
	import { problemOf, type Problem } from '../api/client';
	import { entityCall } from '../api/entity';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import BlockCard from './BlockCard.svelte';
	import ProblemList from './ProblemList.svelte';
	type Block = components['schemas']['Block'];
	let { id, kind, depth }: { id: string; kind: string; depth: number } = $props();

	const capped = depth >= 10;
	let data = $state<Block | null>(null);
	let problem = $state<Problem | null>(null);
	onMount(async () => {
		if (capped) return;
		const r = await entityCall('GET', '/v1/blocks/' + idPath(id));
		problem = problemOf(r.response, r.error);
		data = (r.data as Block | undefined) ?? null;
	});
</script>

{#if capped}
	<p class="muted">Nested {kind} block <code>{id}</code> (deeper levels are not shown here)</p>
{:else if problem}
	<p class="muted">Nested {kind} block</p>
	<ProblemList {problem} />
{:else if data}
	<BlockCard block={data} depth={depth + 1} />
{:else}
	<p class="muted">Loading the nested {kind} block…</p>
{/if}

<style>
	.muted { color: var(--muted); }
	code { font-family: ui-monospace, monospace; }
</style>
