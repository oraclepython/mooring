<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import { idPath } from '../../lib/api/paths';
	import type { components } from '../../lib/api/schema';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Key = components['schemas']['Key'];
	type Zone = components['schemas']['Zone'];
	let keys = $state<Key[]>([]);
	let zones = $state<Zone[]>([]);
	let problem = $state<Problem | null>(null);

	$effect(() => {
		void (async () => {
			const k = await api.GET('/v1/keys');
			const z = await api.GET('/v1/zones');
			problem = problemOf(k.response, k.error) ?? problemOf(z.response, z.error);
			if (k.data) keys = k.data.keys ?? [];
			if (z.data) zones = z.data.zones ?? [];
		})();
	});
</script>

<nav class="crumb"><span>Keys · Zones</span></nav>
<h1>Keys · Zones</h1>
<ProblemList {problem} />
<h2>Keys</h2>
<p><a class="button" href="/keys/new">+ Key</a></p>
<table>
	<thead><tr><th>Name</th><th>Algorithm</th></tr></thead>
	<tbody>
		{#each keys as k (k.id)}
			<tr><td><a href={`/keys/${idPath(k.id ?? '')}`}>{k.name}</a></td><td class="mono">{k.algorithm ?? ''}</td></tr>
		{/each}
	</tbody>
</table>
<h2 id="zones">Zones</h2>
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
