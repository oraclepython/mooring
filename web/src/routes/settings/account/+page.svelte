<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import DataTable from '../../../lib/components/DataTable.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import type { components } from '../../../lib/api/schema';

	let items = $state<components['schemas']['TokenInfo'][]>([]);
	let problem = $state<Problem | null>(null);
	const columns = [
		{ key: 'id', label: 'ID', mono: true },
		{ key: 'scope', label: 'Scope' },
		{ key: 'created_at', label: 'Created' },
		{ key: 'current', label: '' }
	];
	const local = (t: string) => (t ? fmtTime(t, $mooring) : '');

	onMount(async () => {
		try {
			const r = await api.GET('/v1/tokens');
			if (r.data) items = r.data.items;
			else problem = problemOf(r.response, r.error);
		} catch {
			problem = { status: 0, title: 'The tokens could not be read' };
		}
	});
</script>

<h1>Account</h1>
<ProblemList {problem} />
<DataTable {columns} rows={items} empty="No tokens.">
	{#snippet cell(row, col)}
		{#if col.key === 'created_at'}{local(String(row.created_at))}
		{:else if col.key === 'current'}{#if row.current}<span class="chip">this session</span>{/if}
		{:else if col.key === 'scope'}{row.scope === '' ? 'full access' : String(row.scope)}
		{:else}{String(row[col.key] ?? '')}{/if}
	{/snippet}
</DataTable>
<p>Create and delete tokens on the host: <code>mooring-api token create</code>, <code>mooring-api token list</code>, <code>mooring-api token delete ID</code>.</p>

<style>
	.chip { font-size: 11px; background: var(--code-bg); border-radius: 9px; padding: 1px 8px; }
</style>
