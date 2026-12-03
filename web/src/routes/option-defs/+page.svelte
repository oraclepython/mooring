<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import type { components } from '../../lib/api/schema';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Space = components['schemas']['OptionSpace'];
	type Def = components['schemas']['OptionDefinition'];
	let spaces = $state<Space[]>([]);
	let defs = $state<Def[]>([]);
	let problem = $state<Problem | null>(null);

	$effect(() => {
		void (async () => {
			const s = await api.GET('/v1/option-spaces');
			const d = await api.GET('/v1/option-definitions');
			problem = problemOf(s.response, s.error) ?? problemOf(d.response, d.error);
			if (s.data) spaces = s.data.option_spaces ?? [];
			if (d.data) defs = d.data.option_definitions ?? [];
		})();
	});
</script>

<nav class="crumb"><span>Option defs</span></nav>
<h1>Option defs</h1>
<ProblemList {problem} />
<h2>Spaces</h2>
<p><a class="button" href="/option-defs/spaces/new">+ Space</a></p>
<table>
	<thead><tr><th>Name</th><th>Code width</th><th>Length width</th><th>Hash size</th></tr></thead>
	<tbody>
		{#each spaces as s (s.name)}
			<tr>
				<td><a href={`/option-defs/spaces/${encodeURIComponent(s.name ?? '')}`}>{s.name}</a></td>
				<td>{s.code_width ?? ''}</td>
				<td>{s.length_width ?? ''}</td>
				<td>{s.hash_size ?? ''}</td>
			</tr>
		{/each}
	</tbody>
</table>
<h2>Definitions</h2>
<p><a class="button" href="/option-defs/new">+ Definition</a></p>
<table>
	<thead><tr><th>Key</th><th>Code</th><th>Format</th></tr></thead>
	<tbody>
		{#each defs as d (d.key)}
			<tr>
				<td><a class="mono" href={`/option-defs/${encodeURIComponent(d.key ?? '')}`}>{d.key}</a></td>
				<td>{d.code ?? ''}</td>
				<td class="mono">{d.format ?? ''}</td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	.crumb { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
	th { text-align: left; }
</style>
