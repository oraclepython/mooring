<script lang="ts">
	import { onMount } from 'svelte';
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import type { components } from '../../../lib/api/schema';
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import ProblemList from '../../../lib/components/ProblemList.svelte';

	let revisions = $state<components['schemas']['Revision'][]>([]);
	let problem = $state<Problem | null>(null);
	onMount(async () => {
		try {
			const { data, response, error } = await api.GET('/v1/revisions');
			if (data) revisions = data.revisions ?? [];
			else problem = problemOf(response, error);
		} catch {
			problem = { status: 0, title: 'No answer from the API' };
		}
	});
</script>

<h1>Revisions</h1>
<ProblemList {problem} />
<table>
	<thead><tr><th>Id</th><th>Cause</th><th>Summary</th><th>Created</th></tr></thead>
	<tbody>
		{#each revisions as r (r.id)}
			<tr>
				<td class="mono">{(r.id ?? '').slice(0, 8)}</td>
				<td>{r.cause}</td>
				<td>{r.summary}</td>
				<td>{r.created_at ? fmtTime(r.created_at, $mooring) : ''}</td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	.mono { font-family: ui-monospace, monospace; }
</style>
