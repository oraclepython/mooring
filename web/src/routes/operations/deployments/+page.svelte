<script lang="ts">
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import type { components } from '../../../lib/api/schema';
	import ProblemList from '../../../lib/components/ProblemList.svelte';

	let rows = $state<components['schemas']['Deployment'][]>([]);
	let problem = $state<Problem | null>(null);
	$effect(() => {
		void api.GET('/v1/deployments').then(({ data, response, error }) => {
			if (data) rows = data.deployments ?? [];
			else problem = problemOf(response, error);
		});
	});
</script>

<h1>Deployments</h1>
<ProblemList {problem} />
<table>
	<thead><tr><th>Id</th><th>Started</th><th>Status</th><th>Revision</th><th>Backup</th></tr></thead>
	<tbody>
		{#each rows as d}
			<tr>
				<td><a href={`/operations/deployments/${d.id}`}><code>{d.id}</code></a></td>
				<td>{d.started}</td>
				<td>{d.status}{#if d.record_only} (record only){/if}</td>
				<td><code>{d.revision_id}</code></td>
				<td><code>{d.backup ?? ''}</code></td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	table { width: 100%; }
</style>
