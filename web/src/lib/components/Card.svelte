<script lang="ts">
	import type { Snippet } from 'svelte';
	let { title, href, children }: { title: string; href?: string; children?: Snippet } = $props();
</script>

<section class="card">
	<header>
		<h2>{title}</h2>
		{#if href}<a {href} aria-label={`Open ${title}`}>→</a>{/if}
	</header>
	<div class="content">{@render children?.()}</div>
</section>

<style>
	.card { border: 1px solid var(--border); border-radius: 8px; padding: 10px 12px; min-width: 0; }
	header { display: flex; justify-content: space-between; align-items: center; }
	h2 { margin: 0; font-size: 11px; text-transform: uppercase; letter-spacing: 0.5px; color: var(--muted); font-weight: 600; }
	.content { margin-top: 6px; }
</style>
