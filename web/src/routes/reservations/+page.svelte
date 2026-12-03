<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import type { components } from '../../lib/api/schema';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Reservation = components['schemas']['Reservation'];
	let rows = $state<Reservation[]>([]);
	let problem = $state<Problem | null>(null);
	let filter = $state('');
	let shown = $derived.by(() => {
		const q = filter.trim().toLowerCase();
		if (!q) return rows;
		return rows.filter((r) => [r.name, r.mac, ...(r.fixed_addresses ?? [])].some((v) => (v ?? '').toLowerCase().includes(q)));
	});

	$effect(() => {
		void (async () => {
			const { data, response, error } = await api.GET('/v1/reservations');
			problem = problemOf(response, error);
			if (data) rows = data.reservations ?? [];
		})();
	});
</script>

<nav class="crumb"><span>Reservations</span></nav>
<h1>Reservations</h1>
<ProblemList {problem} />
<p>
	<label>Filter <input type="search" bind:value={filter} placeholder="name, MAC or address" /></label>
	<a class="button" href="/reservations/new">+ Host</a>
</p>
<table>
	<thead><tr><th>Name</th><th>MAC</th><th>Fixed addresses</th></tr></thead>
	<tbody>
		{#each shown as r (r.name)}
			<tr>
				<td><a href={`/reservations/${encodeURIComponent(r.name ?? '')}`}>{r.name}</a></td>
				<td class="mono">{r.mac ?? ''}</td>
				<td class="mono">{(r.fixed_addresses ?? []).join(', ')}</td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	.crumb { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
	th { text-align: left; }
</style>
