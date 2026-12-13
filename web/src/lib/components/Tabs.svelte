<script lang="ts">
	let { items, active, label = 'Tabs' }: { items: { label: string; href: string; count?: number }[]; active: string; label?: string } = $props();
</script>

<nav class="tabs" aria-label={label}>
	{#each items as it (it.href + it.label)}
		<a href={it.href} class:on={it.href === active} aria-current={it.href === active ? 'page' : undefined}>{it.label}{#if it.count !== undefined}<span class="c">{it.count}</span>{/if}</a>
	{/each}
</nav>

<style>
	.tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border); margin-bottom: 12px; flex-wrap: wrap; }
	a { padding: 7px 12px; font-size: 12.5px; color: var(--muted); text-decoration: none; }
	a:visited { color: var(--muted); }
	a:hover { color: var(--text); }
	a.on, a.on:visited { color: var(--text); font-weight: 600; border-bottom: 2px solid var(--primary); margin-bottom: -1px; }
	.c { font-size: 10.5px; background: var(--code-bg); border-radius: 9px; padding: 0 6px; margin-left: 4px; }
</style>
