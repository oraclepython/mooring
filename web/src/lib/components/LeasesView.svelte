<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { tick } from 'svelte';
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import LocalPages from './LocalPages.svelte';
	import ProblemList from './ProblemList.svelte';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';

	type Lease = components['schemas']['Lease'];
	type History = components['schemas']['LeaseHistoryItem'];
	type Finding = components['schemas']['LeaseFinding'];

	let { subnetId, selected = null, reloads = 0 }: { subnetId: string; selected?: string | null; reloads?: number } = $props();

	let leases = $state<Lease[]>([]);
	let findings = $state<Finding[]>([]);
	let history = $state<History[]>([]);

	let leasesProblem = $state<Problem | null>(null);
	let historyProblem = $state<Problem | null>(null);
	let leasesAnswered = $state(false);
	// true from the start of a run until the latest run's leases read has answered
	let reading = $state(false);
	let table = $state<HTMLElement | null>(null);
	const problem = $derived(leasesProblem ?? historyProblem);

	// Each run takes a number; an answer that is not for the latest run is dropped.
	let requests = 0;
	$effect(() => {
		void reloads;
		const id = idPath(subnetId);
		const mine = ++requests;
		reading = true;
		void answered(api.GET('/v1/leases', { params: { query: { subnet: id } } }), noRead).then(({ data, response, error }) => {
			if (mine !== requests) return;
			leasesProblem = problemOf(response, error);
			leasesAnswered = true;
			reading = false;
			if (data) {
				leases = data.leases ?? [];
				findings = data.findings ?? [];
			}
		});
		void answered(api.GET('/v1/leases/history', { params: { query: { subnet: id } } }), noRead).then(({ data, response, error }) => {
			if (mine !== requests) return;
			historyProblem = problemOf(response, error);
			if (data) history = data.leases ?? [];
		});
	});

	// The selection last scrolled to: later reloads do not scroll again; no selection forgets it.
	let scrolledTo = $state<string | null>(null);
	// The selected row's place, only until it has been scrolled to: a later reload does not move the page.
	const show = $derived(selected && scrolledTo !== selected ? leases.findIndex((l) => l.id === selected) : -1);
	$effect(() => {
		if (!selected) {
			scrolledTo = null;
			return;
		}
		void leases;
		const want = selected;
		if (scrolledTo === want) return;
		void tick().then(() => {
			if (scrolledTo === want) return;
			const row = [...(table?.querySelectorAll<HTMLElement>('[data-lease]') ?? [])].find((r) => r.dataset.lease === want);
			if (!row) return;
			scrolledTo = want;
			row.scrollIntoView?.({ block: 'center' });
		});
	});
	const missing = $derived(!!selected && leasesAnswered && !reading && !leasesProblem && !leases.some((l) => l.id === selected));

	const when = (t?: string | null) => (t ? fmtTime(t, $mooring) : '');
	// The API sends hardware, uid and client_hostname as "" when absent, so
	// `||`, not `??`, falls through.
	const client = (l: Lease | History) => l.client_hostname || l.hardware || l.uid || '—';
	const mac = (l: Lease) => l.hardware || l.uid || '—';
</script>

<section>
	<h2>Leases</h2>
	<ProblemList {problem} />
	{#if missing}<p role="status">This lease is not in the list; it may have ended. Read leases now.</p>{/if}
	{#if findings.length}
		<ul class="warn">
			{#each findings as f}<li>{f.code}{#if f.address} · {f.address}{/if}: {f.message}</li>{/each}
		</ul>
	{/if}
	{#if leases.length}
		<LocalPages rows={leases} {show}>
			{#snippet children(page: Lease[])}
				<table bind:this={table}>
					<thead><tr><th>Address</th><th>Client</th><th>MAC / uid</th><th>Starts</th><th>Ends</th><th>First seen</th><th></th></tr></thead>
					<tbody>
						{#each page as l (l.id)}
							<tr data-lease={l.id} class:selected={l.id === selected} aria-selected={l.id === selected}>
								<td class="mono">{l.address}</td><td>{client(l)}</td><td class="mono">{mac(l)}</td>
								<td>{when(l.starts)}</td><td>{l.ends ? when(l.ends) : 'never'}</td><td>{when(l.first_seen)}</td>
								<td><a class="button" href={`/network/reservations/new?parent=${encodeURIComponent(subnetId)}&lease=${encodeURIComponent(l.id)}`}>Reserve device</a></td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/snippet}
		</LocalPages>
	{:else if leasesAnswered && !leasesProblem}
		<p class="muted">No active leases</p>
	{/if}
	{#if history.length}
		<details>
			<summary>History ({history.length})</summary>
			<LocalPages rows={history}>
				{#snippet children(page: History[])}
					<table>
						<thead><tr><th>Address</th><th>Client</th><th>Ended</th><th>End state</th></tr></thead>
						<tbody>
							{#each page as h (h.id)}
								<tr><td class="mono">{h.address}</td><td>{client(h)}</td><td>{when(h.ended_at)}</td><td>{h.end_state ?? ''}</td></tr>
							{/each}
						</tbody>
					</table>
				{/snippet}
			</LocalPages>
		</details>
	{/if}
</section>

<style>
	.muted { color: var(--muted); }
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.mono { font-family: ui-monospace, monospace; }
	tr.selected { background: var(--lease-bg); }
</style>
