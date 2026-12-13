<script lang="ts">
	let { items }: { items: { kind: string; text: string }[] } = $props();
</script>

<section class="other">
	<h2>Other</h2>
	<p class="muted">Not edited by Mooring</p>
	{#if items.length}
		<ul class="rows muted">
			{#each items as o}
				<li><code>{o.kind}</code> <code class="mono">{o.text}</code></li>
			{/each}
		</ul>
	{:else}
		<p class="muted">None</p>
	{/if}
</section>

<style>
	.muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
</style>
