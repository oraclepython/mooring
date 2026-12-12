<script lang="ts">
	import type { Snippet } from 'svelte';
	type Col = { key: string; label: string; mono?: boolean; width?: string };
	type Row = Record<string, unknown>;
	let { columns, rows, rowHref, empty = 'Nothing to show.', cell }: { columns: Col[]; rows: Row[]; rowHref?: (row: Row) => string | null; empty?: string; cell?: Snippet<[Row, Col]> } = $props();
	const text = (v: unknown) => (v === null || v === undefined ? '' : String(v));
</script>

<table class="dt">
	<thead>
		<tr>{#each columns as c (c.key)}<th class={c.width ? 'w-' + c.width : undefined}>{c.label}</th>{/each}</tr>
	</thead>
	<tbody>
		{#each rows as row}
			{@const href = rowHref?.(row) ?? null}
			<tr class:link={href !== null}>
				{#each columns as c, i (c.key)}
					<td class:mono={c.mono}>
						{#if i === 0 && href}<a {href}>{#if cell}{@render cell(row, c)}{:else}{text(row[c.key])}{/if}</a>
						{:else if cell}{@render cell(row, c)}
						{:else}{text(row[c.key])}{/if}
					</td>
				{/each}
			</tr>
		{:else}
			<tr><td class="empty" colspan={columns.length}>{empty}</td></tr>
		{/each}
	</tbody>
</table>

<style>
	.dt { width: 100%; border-collapse: collapse; }
	.dt :global(th) { text-align: left; font-size: 11px; text-transform: uppercase; letter-spacing: 0.4px; color: var(--muted); font-weight: 600; padding: 6px 8px; border-bottom: 1px solid var(--border); background: var(--chrome); }
	.dt :global(td) { padding: 6px 8px; border-bottom: 1px solid var(--border); vertical-align: middle; }
	.dt :global(tbody tr + tr td) { border-top: 0; }
	tr.link:hover td { background: var(--primary-tint); }
	.mono { font-size: 12px; }
	.empty { color: var(--muted); text-align: center; padding: 16px 8px; }
	.w-narrow { width: 90px; }
	.w-wide { width: 30%; }
</style>
