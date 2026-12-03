<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import { subnetKey } from '../../lib/api/paths';
	import type { components } from '../../lib/api/schema';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Subnet = components['schemas']['Subnet'];
	let rows = $state<Subnet[]>([]);
	let problem = $state<Problem | null>(null);

	$effect(() => {
		void (async () => {
			const { data, response, error } = await api.GET('/v1/subnets');
			problem = problemOf(response, error);
			if (data) rows = data.subnets ?? [];
		})();
	});
</script>

<nav class="crumb"><span>Subnets</span></nav>
<h1>Subnets</h1>
<ProblemList {problem} />
<p><a class="button" href="/subnets/new">+ Subnet</a></p>
<table>
	<thead><tr><th>Network</th><th>Parent</th><th>Pools</th></tr></thead>
	<tbody>
		{#each rows as s (subnetKey({ network: s.network ?? '', netmask: s.netmask }))}
			<tr>
				<td><a href={`/subnets/${encodeURIComponent(subnetKey({ network: s.network ?? '', netmask: s.netmask }))}`}>{s.network}</a></td>
				<td class="mono">{s.parent ?? ''}</td>
				<td>{(s.pools ?? []).length}</td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	.crumb { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
	th { text-align: left; }
</style>
