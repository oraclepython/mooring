<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { answered, api, problemOf, type Problem } from '../api/client';
	import { entityRoute, idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import { fromQuery } from '../fromsubnet';
	import ProblemList from './ProblemList.svelte';

	type Grid = components['schemas']['SubnetGrid'];
	type Cell = components['schemas']['GridCell'];
	type Sync = components['schemas']['LeasesReadNow'];

	let {
		subnetId,
		revision = $bindable('draft'),
		onselectlease,
		onsynced,
		usage
	}: {
		subnetId: string;
		revision?: 'draft' | 'deployed';
		/** a leased cell was clicked: the page selects the lease in its list */
		onselectlease?: (id: string) => void;
		/** Read leases now answered: the page reloads its leases */
		onsynced?: () => void;
		/** the subnet's counts, shown when it is too large for a grid */
		usage?: { size?: number; pool?: number; reserved?: number; leased?: number };
	} = $props();

	let grid = $state<Grid | null>(null);
	let problem = $state<Problem | null>(null);
	let syncing = $state(false);
	let answer = $state<string | null>(null);
	let syncProblem = $state<Problem | null>(null);

	// Each load takes a number; an answer that is not for the latest request
	// (a slower one for the other revision) is dropped.
	let requests = 0;
	async function load() {
		const mine = ++requests;
		const { data, response, error } = await api.GET('/v1/subnets/{id}/grid', {
			params: { path: { id: idPath(subnetId) }, query: { revision } }
		});
		if (mine !== requests) return;
		problem = problemOf(response, error);
		grid = data ?? null;
	}
	$effect(() => {
		void subnetId;
		void revision;
		void load();
	});

	async function readNow() {
		syncing = true;
		answer = null;
		syncProblem = null;
		const { data, response, error } = await answered(api.POST('/v1/leases/sync'));
		syncing = false;
		syncProblem = problemOf(response, error);
		if (data) answer = describe(data);
		if (data) {
			await load();
			onsynced?.();
		}
	}
	function describe(r: Sync): string {
		if (r.error) return `read failed: ${r.error}`;
		if (r.preview || !r.stored) return 'dhcpd is stopped: preview only, not stored';
		const c = r.counts ?? {};
		return `stored: ${r.leases} leases (added ${c.added ?? 0}, ended ${c.ended ?? 0})`;
	}

	const tooLarge = $derived(problem?.errors?.find((e) => e.code === 'grid_too_large'));
	const rows = $derived.by(() => {
		const cells = grid?.cells ?? [];
		const out: Cell[][] = [];
		for (let i = 0; i < cells.length; i += 16) out.push(cells.slice(i, i + 16));
		return out;
	});
	const octet = (a: string) => a.slice(a.lastIndexOf('.') + 1);
	const label = (a: string) => (grid?.subnet.prefix === 24 ? `.${octet(a)}` : a);
	const asOf = $derived(grid?.as_of ? fmtTime(grid.as_of, $mooring) : null);

	function title(c: Cell): string {
		const parts = [c.address, c.state, ...(c.flags ?? []).filter((f) => f !== 'clickable')];
		if (c.host) parts.push(`host ${c.host.name}`);
		if (c.lease) parts.push(`lease ${c.lease.client}${c.lease.ends ? ` until ${fmtTime(c.lease.ends, $mooring)}` : ''}`);
		return parts.join(' · ');
	}
	const classes = (c: Cell) => ['cell', `state-${c.state}`, ...(c.flags ?? [])].join(' ');
	const reserveHref = (c: Cell) => `/network/reservations/new?address=${encodeURIComponent(c.address)}&parent=${subnetId}`;
	const legend = [
		['network', 'network / broadcast'],
		['reserved', 'reserved'],
		['leased', 'leased'],
		['pool-free', 'pool, free'],
		['unassigned', 'unassigned'],
		['pending', 'pending (draft only)'],
		['clash', 'clash'],
		['abandoned', 'abandoned'],
		['outside-range', 'outside the range']
	];
</script>

<section class="grid-section">
	<h2>Addresses</h2>
	<div class="bar">
		<span class="muted">{asOf ? `leases as of ${asOf}` : 'no leases read yet'}</span>
		<button type="button" onclick={readNow} disabled={syncing}>Read leases now</button>
		<label><input type="radio" name="grid-revision-{subnetId}" value="draft" bind:group={revision} /> Draft</label>
		<label><input type="radio" name="grid-revision-{subnetId}" value="deployed" bind:group={revision} /> Deployed</label>
	</div>
	{#if answer}<p role="status">{answer}</p>{/if}
	<ProblemList problem={syncProblem} />
	{#if tooLarge}
		<p class="muted" role="status">{tooLarge.message}.</p>
		{#if usage}<p>{usage.leased} leased · {usage.reserved} reserved · {usage.pool} in pools · {usage.size} addresses</p>{/if}
	{:else}
		<ProblemList {problem} />
	{/if}
	{#if grid}
		<ul class="legend" aria-label="Legend">
			{#each legend as [key, text]}<li><span class="swatch state-{key} {key}"></span> {text}</li>{/each}
		</ul>
		<div class="grid">
			{#each rows as row}
				<span class="rowlabel mono">{label(row[0].address)}</span>
				{#each row as c (c.address)}
					{#if c.state === 'reserved' && c.host && entityRoute(c.host.id)}
						<a class={classes(c)} href={entityRoute(c.host.id) + fromQuery(subnetId)} title={title(c)}>{octet(c.address)}</a>
					{:else if c.state === 'leased' && c.lease}
						<button type="button" class={classes(c)} title={title(c)} onclick={() => onselectlease?.(c.lease!.id)}>{octet(c.address)}</button>
					{:else if c.flags?.includes('clickable')}
						<a class={classes(c)} href={reserveHref(c)} title={title(c)}>{octet(c.address)}</a>
					{:else}
						<span class={classes(c)} title={title(c)}>{octet(c.address)}</span>
					{/if}
				{/each}
			{/each}
		</div>
	{/if}
</section>

<style>
	.muted { color: var(--muted); }
	.bar { display: flex; gap: 1rem; align-items: center; flex-wrap: wrap; }
	.grid { display: grid; grid-template-columns: 4.5rem repeat(16, 2.2rem); gap: 2px; margin: 0.5rem 0; overflow-x: auto; }
	.rowlabel { color: var(--muted); font-size: 0.8em; align-self: center; }
	.cell { box-sizing: border-box; position: relative; height: 1.8rem; display: flex; align-items: center; justify-content: center; font: 0.75rem ui-monospace, monospace; border: 1px solid var(--border); background: var(--bg); color: var(--text); text-decoration: none; padding: 0; }
	a.cell:visited { color: var(--text); }
	.state-network, .state-broadcast { background: var(--chrome); color: var(--muted); }
	.state-reserved { background: var(--reserved-bg); }
	.state-leased { background: var(--lease-bg); }
	.state-pool-free { background: var(--warn-bg); }
	.state-unassigned { background: var(--bg); }
	.state-unassigned.static-range { background: var(--chrome); }
	.state-unassigned.clickable.reservation-range { border: 1px dotted var(--text); }
	.pending { background-image: repeating-linear-gradient(45deg, transparent 0 3px, var(--border) 3px 5px); }
	.clash { outline: 2px solid var(--error); outline-offset: -2px; }
	.abandoned { outline: 2px solid var(--orange); outline-offset: -2px; }
	.outside-range::after { content: ''; position: absolute; top: 1px; right: 1px; width: 5px; height: 5px; border-radius: 50%; background: var(--muted); }
	a.cell, button.cell { cursor: pointer; }
	.legend { list-style: none; display: flex; flex-wrap: wrap; gap: 0.75rem; padding: 0; font-size: 0.85em; }
	.swatch { display: inline-block; position: relative; width: 0.9rem; height: 0.9rem; vertical-align: middle; border: 1px solid var(--border); }
	.swatch.state-unassigned { background: var(--bg); }
</style>
