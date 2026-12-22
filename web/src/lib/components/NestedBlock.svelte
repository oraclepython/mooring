<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { problemOf, type Problem } from '../api/client';
	import { entityCall } from '../api/entity';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import BlockCard from './BlockCard.svelte';
	import type { BlockUi } from './BlockCard.svelte';
	import ProblemList from './ProblemList.svelte';
	type Block = components['schemas']['Block'];
	let { id, kind, depth, ui, etag }: { id: string; kind: string; depth: number; ui?: BlockUi; etag?: string } = $props();

	const capped = depth >= 10;
	let data = $state<Block | null>(null);
	let problem = $state<Problem | null>(null);
	let gone = false;
	onDestroy(() => (gone = true));
	onMount(async () => {
		if (capped) return;
		const listed = etag;
		const r = await entityCall('GET', '/v1/blocks/' + idPath(id));
		problem = problemOf(r.response, r.error);
		data = (r.data as Block | undefined) ?? null;
		const read = r.response.headers.get('ETag');
		if (!gone && listed && read && read !== listed) ui?.stale();
	});
</script>

{#if capped}
	<p class="muted">Nested {kind} block <code>{id}</code> (deeper levels are not shown here)</p>
{:else if problem}
	<p class="muted">Nested {kind} block</p>
	<ProblemList {problem} />
{:else if data}
	<BlockCard block={data} depth={depth + 1} {ui} {etag} />
{:else}
	<p class="muted">Loading the nested {kind} block…</p>
{/if}

<style>
	.muted { color: var(--muted); }
	code { font-family: ui-monospace, monospace; }
</style>
