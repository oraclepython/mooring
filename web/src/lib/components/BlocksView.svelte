<script lang="ts">
	import type { components } from '../api/schema';
	import BlockCard from './BlockCard.svelte';
	type Block = components['schemas']['Block'];
	let { blocks }: { blocks: Block[] } = $props();
</script>

{#if blocks.length === 0}
	<p>No blocks.</p>
	<p class="muted">Blocks are edited through the API for now.</p>
{:else}
	{#each blocks as b (b.id ?? b)}
		<BlockCard block={b} />
	{/each}
{/if}

<style>
	.muted { color: var(--muted); }
</style>
