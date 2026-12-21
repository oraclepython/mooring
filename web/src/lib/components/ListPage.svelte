<script lang="ts">
	import { mooring } from '../stores/mooring';
	import type { Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { noRead, type Problem } from '../api/client';
	import { exportHref, readQuery, writeQuery } from '../listquery';
	import DataTable from './DataTable.svelte';
	import FilterBar from './FilterBar.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	type Field = { name: string; label: string; kind: 'text' | 'select'; options?: { value: string; label: string }[]; placeholder?: string };
	type Col = { key: string; label: string; mono?: boolean; width?: string };
	type Row = Record<string, unknown>;
	type Answer = { rows: Row[]; total: number; problem: Problem | null };
	let { title, noun, fields, columns, load, rowHref, newHref, newLabel, intro, exportPath, exportConf = false }: {
		title: string;
		noun: string;
		fields: Field[];
		columns: Col[];
		load: (q: { filters: Record<string, string>; offset: number; limit: number }) => Promise<Answer>;
		rowHref?: (row: Row) => string | null;
		newHref?: string;
		newLabel?: string;
		/** a line under the title, above the filter */
		intro?: Snippet;
		/** the API list path segment; when set, export links appear in the bar */
		exportPath?: string;
		/** also offer the dhcpd.conf export */
		exportConf?: boolean;
	} = $props();

	let rows = $state<Row[]>([]);
	let total = $state(0);
	let problem = $state<Problem | null>(null);
	const query = $derived(readQuery(page.url, fields.map((f) => f.name), $mooring?.settings.page_size ?? 25));
	const go = (filters: Record<string, string>, offset: number, limit: number) =>
		goto(page.url.pathname + writeQuery(filters, offset, limit, $mooring?.settings.page_size ?? 25), { reset: false });

	// Only the answer to the latest query is shown: an older, slower answer
	// arriving after a newer one is dropped.
	let seq = 0;
	$effect(() => {
		const q = query;
		const mine = ++seq;
		void (async () => {
			const a = await load(q).catch((): Answer => ({ rows: [], total: 0, problem: noRead }));
			if (mine !== seq) return;
			problem = a.problem;
			if (!a.problem && a.total > 0 && q.offset >= a.total) {
				void go(q.filters, Math.floor((a.total - 1) / q.limit) * q.limit, q.limit);
				return;
			}
			if (!a.problem) {
				rows = a.rows;
				total = a.total;
			}
		})();
	});
</script>

<nav class="crumb"><span>{title}</span></nav>
<h1>{title}</h1>
{@render intro?.()}
<ProblemList {problem} />
<div class="bar">
	<div class="grow"><FilterBar {fields} applied={query.filters} onapply={(v) => go(v, 0, query.limit)} /></div>
	{#if exportPath}
		<a class="button" href={exportHref(exportPath, 'csv', query.filters)} download>Export CSV</a>
		{#if exportConf}<a class="button" href={exportHref(exportPath, 'conf', query.filters)} download>Export dhcpd.conf</a>{/if}
	{/if}
	{#if newHref}<a class="button" href={newHref}>{newLabel}</a>{/if}
</div>
<DataTable {columns} {rows} {rowHref} empty={Object.keys(query.filters).length ? `No ${noun} match.` : `No ${noun}.`} />
<Pager {total} offset={query.offset} limit={query.limit} onpage={(o) => go(query.filters, o, query.limit)} onsize={(l) => go(query.filters, 0, l)} />

<style>
	.crumb { color: var(--muted); }
	.bar { display: flex; gap: 8px; align-items: flex-start; justify-content: space-between; }
	.grow { flex: 1; }
</style>
