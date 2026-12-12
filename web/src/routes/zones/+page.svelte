<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import { idPath } from '../../lib/api/paths';
	import type { components } from '../../lib/api/schema';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Zone = components['schemas']['Zone'];
	let zones = $state<Zone[]>([]);
	let problem = $state<Problem | null>(null);

	$effect(() => {
		void (async () => {
			const z = await api.GET('/v1/zones');
			problem = problemOf(z.response, z.error);
			if (z.data) zones = z.data.zones ?? [];
		})();
	});
</script>

<nav class="crumb"><span>Zones</span></nav>
<h1>Zones</h1>
<ProblemList {problem} />
<p><a class="button" href="/zones/new">+ Zone</a></p>
<table>
	<thead><tr><th>Name</th><th>Primary</th><th>Secondary</th><th>Key</th></tr></thead>
	<tbody>
		{#each zones as z (z.id)}
			<tr>
				<td><a href={`/zones/${idPath(z.id ?? '')}`}>{z.name}</a></td>
				<td class="mono">{(z.primary ?? []).join(', ')}</td>
				<td class="mono">{(z.secondary ?? []).join(', ')}</td>
				<td class="mono">{z.key_name ?? ''}</td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	.crumb { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
</style>
