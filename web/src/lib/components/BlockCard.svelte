<script lang="ts">
	import type { components } from '../api/schema';
	import NestedBlock from './NestedBlock.svelte';
	type Block = components['schemas']['Block'];
	type Branch = components['schemas']['BlockBranch'];
	type Item = components['schemas']['BodyItem'];
	let { block, depth = 0 }: { block: Block; depth?: number } = $props();

	const header = (b: Block) => b.expr_text || (b.events?.length ? b.events.join(' or ') : (b.name ?? ''));
	// The branches of a block, labelled; their bodies are shown as the backend returns them.
	function branches(b: Block): { label: string; head: string; branch: Branch }[] {
		const out: { label: string; head: string; branch: Branch }[] = [];
		for (const x of b.elsifs ?? []) out.push({ label: 'elsif', head: x.expr_text ?? '', branch: x });
		if (b.else) out.push({ label: 'else', head: '', branch: b.else });
		for (const x of b.cases ?? []) out.push({ label: 'case', head: x.value_text ?? '', branch: x });
		if (b.default) out.push({ label: 'default', head: '', branch: b.default });
		return out;
	}
</script>

{#snippet body(items: Item[])}
	<ul class="body">
		{#each items as it, i (it.block ?? i)}
			{#if it.block}<li><NestedBlock id={it.block} kind={it.kind ?? ''} {depth} /></li>
			{:else if it.text}<li><code>{it.text}</code></li>{/if}
		{/each}
	</ul>
{/snippet}

<section class="block">
	<p class="head"><strong>{block.kind}</strong> <code>{header(block)}</code></p>
	{@render body(block.body ?? [])}
	{#each branches(block) as br}
		<p class="head"><strong>{br.label}</strong>{#if br.head} <code>{br.head}</code>{/if}</p>
		{@render body(br.branch.body ?? [])}
	{/each}
</section>

<style>
	.block { margin-bottom: 1rem; }
	.head { margin: 0.25rem 0; }
	.body { list-style: none; padding: 0 0 0 1.5rem; margin: 0; }
	code { font-family: ui-monospace, monospace; }
</style>
