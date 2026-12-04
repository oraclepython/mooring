<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import type { components } from '../../lib/api/schema';
	import { idPath } from '../../lib/api/paths';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Reservation = components['schemas']['Reservation'];
	let rows = $state<Reservation[]>([]);
	let problem = $state<Problem | null>(null);
	let filter = $state('');
	const matches = (r: Reservation, q: string) =>
		[r.name, r.mac, ...(r.fixed_addresses ?? [])].some((v) => (v ?? '').toLowerCase().includes(q));
	// Display ordering only: the API decides each host's subnet.
	const netOrder = (label: string) => label.split('_')[0].split('.').reduce((n, o) => n * 256 + Number(o), 0);
	let groups = $derived.by(() => {
		const q = filter.trim().toLowerCase();
		// Grouped by the subnet's id; its readable label is the heading.
		const by = new Map<string | null, { label: string | null; hosts: Reservation[] }>();
		for (const r of rows) {
			const k = r.subnet ?? null;
			const g = by.get(k) ?? { label: r.subnet_label ?? null, hosts: [] };
			g.hosts.push(r);
			by.set(k, g);
		}
		const keys = [...by.keys()].sort((a, b) => (a === null ? 1 : b === null ? -1 : netOrder(by.get(a)!.label ?? '') - netOrder(by.get(b)!.label ?? '')));
		return keys
			.map((key) => {
				const { label, hosts: all } = by.get(key)!;
				return { key, label, total: all.length, hosts: q ? all.filter((r) => matches(r, q)) : all };
			})
			.filter((g) => g.hosts.length > 0);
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
{#each groups as g (g.key)}
	<section>
		<h2>
			{#if g.key && g.label}<a href={`/subnets/${encodeURIComponent(g.label)}`}>{g.label.replace('_', '/')}</a>{:else}Not in a subnet{/if}
			<span class="count">{filter.trim() ? `${g.hosts.length} / ${g.total}` : g.total} {g.total === 1 ? 'host' : 'hosts'}</span>
		</h2>
		<table class="hosts">
			<colgroup><col class="c-name" /><col class="c-mac" /><col class="c-fixed" /></colgroup>
			<thead><tr><th>Name</th><th>MAC</th><th>Fixed addresses</th></tr></thead>
			<tbody>
				{#each g.hosts as r (r.id)}
					<tr>
						<td><a href={`/reservations/${idPath(r.id ?? '')}`}>{r.name}</a></td>
						<td class="mono">{r.mac ?? ''}</td>
						<td class="mono">{(r.fixed_addresses ?? []).join(', ')}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</section>
{:else}
	<p>No reservations.</p>
{/each}

<style>
	.crumb { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
	table.hosts { width: 100%; table-layout: fixed; }
	.c-name { width: 40%; }
	.c-mac { width: 22%; }
	.c-fixed { width: 38%; }
	td { overflow-wrap: anywhere; }
	.count { color: var(--muted); font-size: 0.8em; font-weight: normal; margin-left: 0.5em; }
</style>
