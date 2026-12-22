<script lang="ts">
	import type { components } from '../api/schema';
	import BlockCard from './BlockCard.svelte';
	import type { BlockUi } from './BlockCard.svelte';
	type Block = components['schemas']['Block'];
	let { blocks, ui, etag }: { blocks: Block[]; ui?: BlockUi; etag?: string } = $props();
</script>

{#if blocks.length === 0}
	<p>No blocks.</p>
{:else}
	{#each blocks as b (b.id ?? b)}
		<BlockCard block={b} {ui} {etag} />
	{/each}
{/if}
