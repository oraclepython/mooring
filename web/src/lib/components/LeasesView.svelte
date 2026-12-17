<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { api } from '../api/client';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';

	type Lease = components['schemas']['Lease'];
	type History = components['schemas']['LeaseHistoryItem'];
	type Finding = components['schemas']['LeaseFinding'];

	let { subnetId, selected = null, reloads = 0 }: { subnetId: string; selected?: string | null; reloads?: number } = $props();

	let leases = $state<Lease[]>([]);
	let findings = $state<Finding[]>([]);
	let history = $state<History[]>([]);

	$effect(() => {
		void reloads;
		const id = idPath(subnetId);
		void api.GET('/v1/leases', { params: { query: { subnet: id } } }).then(({ data }) => {
			leases = data?.leases ?? [];
			findings = data?.findings ?? [];
		});
		void api.GET('/v1/leases/history', { params: { query: { subnet: id } } }).then(({ data }) => {
			history = data?.leases ?? [];
		});
	});

	const when = (t?: string | null) => (t ? fmtTime(t, $mooring) : '');
	// The API sends hardware, uid and client_hostname as "" when absent, so
	// `||`, not `??`, falls through.
	const client = (l: Lease | History) => l.client_hostname || l.hardware || l.uid || '—';
	const mac = (l: Lease) => l.hardware || l.uid || '—';
</script>

<section>
	<h2>Leases</h2>
	{#if findings.length}
		<ul class="warn">
			{#each findings as f}<li>{f.code}{#if f.address} · {f.address}{/if}: {f.message}</li>{/each}
		</ul>
	{/if}
	{#if leases.length}
		<table>
			<thead><tr><th>Address</th><th>Client</th><th>MAC / uid</th><th>Starts</th><th>Ends</th><th>First seen</th><th></th></tr></thead>
			<tbody>
				{#each leases as l (l.id)}
					<tr class:selected={l.id === selected} aria-selected={l.id === selected}>
						<td class="mono">{l.address}</td><td>{client(l)}</td><td class="mono">{mac(l)}</td>
						<td>{when(l.starts)}</td><td>{l.ends ? when(l.ends) : 'never'}</td><td>{when(l.first_seen)}</td>
						<td><a class="button" href={`/network/reservations/new?parent=${encodeURIComponent(subnetId)}&lease=${encodeURIComponent(l.id)}`}>Reserve device</a></td>
					</tr>
				{/each}
			</tbody>
		</table>
	{:else}
		<p class="muted">No active leases</p>
	{/if}
	{#if history.length}
		<details>
			<summary>History ({history.length})</summary>
			<table>
				<thead><tr><th>Address</th><th>Client</th><th>Ended</th><th>End state</th></tr></thead>
				<tbody>
					{#each history as h (h.id)}
						<tr><td class="mono">{h.address}</td><td>{client(h)}</td><td>{when(h.ended_at)}</td><td>{h.end_state ?? ''}</td></tr>
					{/each}
				</tbody>
			</table>
		</details>
	{/if}
</section>

<style>
	.muted { color: var(--muted); }
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.mono { font-family: ui-monospace, monospace; }
	tr.selected { background: var(--lease-bg); }
</style>
