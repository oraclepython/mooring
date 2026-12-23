<script lang="ts">
	import { page } from '$app/state';
	import { AREAS, areaOf, type Area } from '../areas';
	import { batch } from '../stores/batch';
	import { unread } from '../stores/notifications';
	const current = $derived(areaOf(page.url.pathname));
	const badge = (key: string): number => (key === 'operations' ? $batch.length : key === 'monitoring' ? $unread : 0);
</script>

{#snippet link(a: Area)}
	<a href={a.tabs[0]?.href ?? '/'} class:on={a.key === current} class:bot={a.bottom} aria-current={a.key === current ? 'page' : undefined}>
		<b aria-hidden="true">{a.icon}</b>
		<span>{a.label}</span>
		{#if badge(a.key) > 0}<span class="badge" aria-label={a.key === 'operations' ? `${badge(a.key)} in batch` : `${badge(a.key)} unread`}>{badge(a.key)}</span>{/if}
	</a>
{/snippet}

<nav class="areas" aria-label="Areas">
	<div class="top">
		{#each AREAS.filter((a) => !a.bottom) as a (a.key)}{@render link(a)}{/each}
	</div>
	{#each AREAS.filter((a) => a.bottom) as a (a.key)}{@render link(a)}{/each}
</nav>

<style>
	/* The bar is as tall as the page; its two ends stick to the window, so neither needs the header's height. */
	.areas { width: 96px; flex: none; background: var(--chrome); border-right: 1px solid var(--border); display: flex; flex-direction: column; justify-content: space-between; padding: 8px 6px; gap: 2px; box-sizing: border-box; }
	.top { display: flex; flex-direction: column; gap: 2px; position: sticky; top: 8px; }
	a { display: flex; flex-direction: column; align-items: center; gap: 2px; padding: 9px 4px; border-radius: 8px; color: var(--muted); font-size: 11.5px; text-align: center; text-decoration: none; position: relative; }
	a:visited { color: var(--muted); }
	a:hover { color: var(--text); }
	a b { font-size: 18px; font-weight: 400; }
	a.bot { position: sticky; bottom: 8px; background: var(--chrome); }
	a.on, a.on:visited { background: var(--primary-tint); color: var(--primary); font-weight: 600; }
	.badge { position: absolute; top: 4px; right: 10px; background: var(--error); color: var(--on-primary); border-radius: 8px; font-size: 9.5px; padding: 0 5px; }
</style>
