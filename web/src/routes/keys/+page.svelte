<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import { idPath } from '../../lib/api/paths';
	import type { components } from '../../lib/api/schema';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Key = components['schemas']['Key'];
	let keys = $state<Key[]>([]);
	let problem = $state<Problem | null>(null);

	$effect(() => {
		void (async () => {
			const k = await api.GET('/v1/keys');
			problem = problemOf(k.response, k.error);
			if (k.data) keys = k.data.keys ?? [];
		})();
	});
</script>

<nav class="crumb"><span>Keys</span></nav>
<h1>Keys</h1>
<ProblemList {problem} />
<p><a class="button" href="/keys/new">+ Key</a></p>
<table>
	<thead><tr><th>Name</th><th>Algorithm</th></tr></thead>
	<tbody>
		{#each keys as k (k.id)}
			<tr><td><a href={`/keys/${idPath(k.id ?? '')}`}>{k.name}</a></td><td class="mono">{k.algorithm ?? ''}</td></tr>
		{/each}
	</tbody>
</table>

<style>
	.crumb { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
</style>
