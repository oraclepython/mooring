<script module lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	/** what the Blocks tab adds to a card; without it a card only shows */
	export type BlockUi = {
		controls: Snippet<[components['schemas']['Block']]>;
		form: Snippet<[components['schemas']['Block']]>;
		below: Snippet<[components['schemas']['Block']]>;
		editing: string | null;
		/** a nested block was read at another ETag than the list */
		stale: () => void;
	};
</script>

<script lang="ts">
	import { headerOf } from '../blockform';
	import NestedBlock from './NestedBlock.svelte';
	type Block = components['schemas']['Block'];
	type Branch = components['schemas']['BlockBranch'];
	type Item = components['schemas']['BodyItem'];
	let { block, depth = 0, ui, etag }: { block: Block; depth?: number; ui?: BlockUi; etag?: string } = $props();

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
	<ul class="lines">
		{#each items as it, i (it.block ?? i)}
			{#if it.block}<li><NestedBlock id={it.block} kind={it.kind ?? ''} {depth} {ui} {etag} /></li>
			{:else if it.text}<li><code>{it.text}</code></li>{/if}
		{/each}
	</ul>
{/snippet}

<section class="block">
	{#if ui && ui.editing === block.id}
		{@render ui.form(block)}
	{:else}
		<div class="head top"><span><strong>{block.kind}</strong> <code>{headerOf(block)}</code></span>{#if ui}{@render ui.controls(block)}{/if}</div>
		{@render body(block.body ?? [])}
		{#each branches(block) as br}
			<p class="head"><strong>{br.label}</strong>{#if br.head}{' '}<code>{br.head}</code>{/if}</p>
			{@render body(br.branch.body ?? [])}
		{/each}
		{@render ui?.below(block)}
	{/if}
</section>

<style>
	.block { margin-bottom: 1rem; max-width: 72rem; }
	.top { display: grid; grid-template-columns: minmax(0, 1fr) max-content; gap: 4px 16px; align-items: center; overflow-wrap: anywhere; }
	@media (max-width: 800px) { .top { display: block; } }
	.head { margin: 0.25rem 0; }
	.lines { list-style: none; padding: 0 0 0 1.5rem; margin: 0; }
	code { font-family: ui-monospace, monospace; }
</style>
