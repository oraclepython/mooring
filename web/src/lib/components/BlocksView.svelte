<script lang="ts">
	import type { components } from '../api/schema';
	type Block = components['schemas']['Block'];
	type Branch = components['schemas']['BlockBranch'];
	let { blocks }: { blocks: Block[] } = $props();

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

{#if blocks.length === 0}
	<p>No blocks.</p>
	<p class="muted">Blocks are edited through the API for now.</p>
{:else}
	{#each blocks as b}
		<section class="block">
			<p class="head"><strong>{b.kind}</strong> <code>{header(b)}</code></p>
			<ul class="body">
				{#each b.body ?? [] as it}{#if it.text}<li><code>{it.text}</code></li>{/if}{/each}
			</ul>
			{#each branches(b) as br}
				<p class="head"><strong>{br.label}</strong>{#if br.head} <code>{br.head}</code>{/if}</p>
				<ul class="body">
					{#each br.branch.body ?? [] as it}{#if it.text}<li><code>{it.text}</code></li>{/if}{/each}
				</ul>
			{/each}
		</section>
	{/each}
{/if}

<style>
	.muted { color: var(--muted); }
	.block { margin-bottom: 1rem; }
	.head { margin: 0.25rem 0; }
	.body { list-style: none; padding: 0 0 0 1.5rem; margin: 0; }
	code { font-family: ui-monospace, monospace; }
</style>
