<script lang="ts">
	import type { Snippet } from 'svelte';
	import { exportHref } from '../listquery';
	import { pagedList, type PageAnswer } from '../paged.svelte';
	import DataTable from './DataTable.svelte';
	import FilterBar from './FilterBar.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	type Field = { name: string; label: string; kind: 'text' | 'select'; options?: { value: string; label: string }[]; placeholder?: string };
	type Col = { key: string; label: string; mono?: boolean; width?: string };
	type Row = Record<string, unknown>;
	let { title, noun, fields, columns, load, rowHref, newHref, newLabel, intro, exportPath, exportConf = false, format }: {
		title: string;
		noun: string;
		fields: Field[];
		columns: Col[];
		load: (q: { filters: Record<string, string>; offset: number; limit: number }) => Promise<PageAnswer<Row>>;
		rowHref?: (row: Row) => string | null;
		newHref?: string;
		newLabel?: string;
		/** a line under the title, above the filter */
		intro?: Snippet;
		/** the API list path segment; when set, export links appear in the bar */
		exportPath?: string;
		/** also offer the dhcpd.conf export */
		exportConf?: boolean;
		/** formats a cell when it is shown, so a changed setting shows at once */
		format?: (key: string, value: unknown) => string;
	} = $props();

	const list = pagedList<Row>({ names: () => fields.map((f) => f.name), load: (q) => load(q) });
	const rows = $derived(list.rows);
	const shown = $derived(format ? rows.map((r) => Object.fromEntries(Object.entries(r).map(([k, v]) => [k, format(k, v)]))) : rows);
	const query = $derived(list.query);
</script>

<nav class="crumb"><span>{title}</span></nav>
<h1>{title}</h1>
{@render intro?.()}
<ProblemList problem={list.problem} />
<div class="bar">
	<div class="grow"><FilterBar {fields} applied={query.filters} onapply={(v) => list.go(v, 0, query.limit)} /></div>
	{#if exportPath}
		<a class="button" href={exportHref(exportPath, 'csv', query.filters)} download>Export CSV</a>
		{#if exportConf}<a class="button" href={exportHref(exportPath, 'conf', query.filters)} download>Export dhcpd.conf</a>{/if}
	{/if}
	{#if newHref}<a class="button" href={newHref}>{newLabel}</a>{/if}
</div>
<DataTable {columns} rows={shown} rowHref={rowHref && ((r) => rowHref(rows[shown.indexOf(r)]))} empty={Object.keys(query.filters).length ? `No ${noun} match.` : `No ${noun}.`} />
<Pager total={list.total} offset={query.offset} limit={query.limit} onpage={list.page} onsize={list.size} />

<style>
	.crumb { color: var(--muted); }
	.bar { display: flex; gap: 8px; align-items: flex-start; justify-content: space-between; }
	.grow { flex: 1; }
</style>
