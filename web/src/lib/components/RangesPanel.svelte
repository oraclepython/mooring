<script lang="ts">
	// Every range of the subnet; each row's only action is Stage. All checks are the backend's.
	import { untrack } from 'svelte';
	import { get } from 'svelte/store';
	import { api, type Problem } from '../api/client';
	import { draftEtag } from '../api/etag';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import { stage, candidate, stepErrors } from '../stage';
	import { batch, type BatchOp } from '../stores/batch';
	import { onDrift } from '../stores/drift';
	import { draft } from '../stores/draft';
	import RangeStrip from './RangeStrip.svelte';

	type Finding = components['schemas']['Finding'];
	type PoolRange = { low: string; high?: string; dynamic_bootp?: boolean };
	type Pool = { id: string; key: string; ranges: PoolRange[] };
	let { subnetId, network }: { subnetId: string; network: string } = $props();

	let ns10 = $state(false);
	let drafts = $state<{ static_range?: string; reservation_range?: string }>({});
	let pools = $state<Pool[]>([]);
	let loaded = $state<'loading' | 'ok' | 'error'>('loading');
	let loadedEtag = $state('');

	// load assigns the new state only after every GET has answered; a failed read never leaves partial data to stage from.
	let gen = 0;
	let loadedFor = '';
	async function load() {
		const my = ++gen;
		// a refresh keeps the table (and the focus in it); another subnet shows no rows of the first
		if (loaded !== 'ok' || loadedFor !== subnetId) loaded = 'loading';
		loadedFor = subnetId;
		try {
			const etag = await draftEtag();
			if (etag === null) throw new Error('etag');
			const prof = await api.GET('/v1/profile');
			if (!prof.response.ok && prof.response.status !== 404) throw new Error('profile');
			const isNs10 = prof.response.ok && prof.data?.name === 'ns10';
			let d: { static_range?: string; reservation_range?: string } = {};
			if (isNs10) {
				const r = await api.GET('/v1/profile/subnets/{id}', { params: { path: { id: subnetId } } });
				if (r.response.ok && r.data) d = { static_range: r.data.static_range, reservation_range: r.data.reservation_range };
				else if (r.response.status !== 404) throw new Error('ranges');
			}
			const p = await api.GET('/v1/pools', { params: { query: { subnet: subnetId } } });
			if (!p.response.ok) throw new Error('pools');
			if (my !== gen) return;
			ns10 = isNs10;
			drafts = d;
			pools = ((p.data?.pools ?? []) as unknown as Pool[]).map((x) => ({ id: x.id, key: x.key, ranges: x.ranges ?? [] }));
			loadedEtag = etag;
			loaded = 'ok';
		} catch {
			if (my === gen) loaded = 'error';
		}
	}
	$effect(() => {
		void subnetId;
		untrack(() => void load()); // load reads `loaded`: the effect must follow the subnet only
	});

	// B-121: a drift event or a change of the draft numbers re-reads the panel; never while a Stage runs, then once after it.
	let pendingReload = false;
	function refresh() {
		if (staging) pendingReload = true;
		else void load();
	}
	$effect(() => {
		const off = onDrift(() => refresh());
		let last: string | null = null;
		const offDraft = draft.subscribe((d) => {
			const k = `${d.changes}/${d.warnings}`;
			if (last !== null && k !== last) refresh();
			last = k;
		});
		return () => {
			off();
			offDraft();
		};
	});

	const profilePath = $derived('/v1/profile/subnets/' + idPath(subnetId));
	const split = (s: string | undefined) => {
		const [low = '', high = ''] = (s ?? '').split('-');
		return { low, high };
	};
	const join = (low: string, high: string) => (low.trim() === '' && high.trim() === '' ? undefined : `${low.trim()}-${high.trim()}`);

	type Row = { key: string; label: string; low: string; high: string; step: number | null; kind: 'static' | 'reservation' | 'pool'; poolId?: string; k?: number };
	const rows = $derived.by(() => {
		const ops = $batch;
		const out: Row[] = [];
		const pj = ops.findIndex((o) => o.method === 'PUT' && o.path === profilePath);
		const pb = pj >= 0 ? ((ops[pj].body ?? {}) as { static_range?: string; reservation_range?: string }) : drafts;
		if (ns10) {
			for (const [kind, label, v] of [['static', 'Static', pb.static_range], ['reservation', 'Reservation', pb.reservation_range]] as const) {
				out.push({ key: kind, label, ...split(v), step: pj >= 0 ? pj + 1 : null, kind });
			}
		}
		for (const p of pools) {
			const j = ops.findIndex((o) => o.method === 'PATCH' && o.path === '/v1/pools/' + idPath(p.id) && (o.body as { ranges?: unknown })?.ranges !== undefined);
			const rs = j >= 0 ? ((ops[j].body as { ranges: PoolRange[] }).ranges) : p.ranges;
			rs.forEach((r, k) => out.push({ key: `${p.id}#${k}`, label: `Pool ${p.key} · range #${k}`, low: r.low, high: r.high ?? r.low, step: j >= 0 ? j + 1 : null, kind: 'pool', poolId: p.id, k }));
		}
		return out;
	});

	let inputs = $state<Record<string, { low: string; high: string }>>({});
	let seen: Record<string, string> = {};
	$effect(() => {
		for (const r of rows) {
			const sig = r.low + '|' + r.high;
			if (seen[r.key] !== sig) {
				seen[r.key] = sig;
				inputs[r.key] = { low: r.low, high: r.high };
			}
		}
	});

	let staging = $state(false);
	let answers = $state<Record<string, { problem: Problem | null; step: number; warnings: Finding[] }>>({});

	function opFor(r: Row, low: string, high: string): BatchOp {
		const form = '/network/subnets/' + idPath(subnetId) + '/general';
		if (r.kind === 'pool') {
			const p = pools.find((x) => x.id === r.poolId)!;
			const ops = get(batch);
			const q = ops.find((o) => o.method === 'PATCH' && o.path === '/v1/pools/' + idPath(p.id) && (o.body as { ranges?: unknown })?.ranges !== undefined);
			const cur = q ? ((q.body as { ranges: PoolRange[] }).ranges) : p.ranges;
			const ranges = cur.map((x, i) => {
				if (i !== r.k) return x;
				const n: PoolRange = { ...x, low: low.trim() };
				if (high.trim() !== '' && high.trim() !== low.trim()) n.high = high.trim();
				else delete n.high;
				return n;
			});
			return { method: 'PATCH', path: '/v1/pools/' + idPath(p.id), body: { ranges }, form };
		}
		const q = get(batch).find((o) => o.method === 'PUT' && o.path === profilePath);
		const cur = q ? ((q.body ?? {}) as { static_range?: string; reservation_range?: string }) : drafts;
		const body: { static_range?: string; reservation_range?: string } = {};
		const mine = join(low, high);
		const st = r.kind === 'static' ? mine : cur.static_range;
		const rv = r.kind === 'reservation' ? mine : cur.reservation_range;
		if (st) body.static_range = st;
		if (rv) body.reservation_range = rv;
		return { method: 'PUT', path: profilePath, body, form };
	}

	async function go(r: Row) {
		const v = inputs[r.key] ?? { low: r.low, high: r.high };
		staging = true;
		try {
			const op = opFor(r, v.low, v.high);
			const step = candidate(get(batch), op).step;
			const a = await stage(op, undefined, loadedEtag);
			answers[r.key] = a.ok ? { problem: null, step, warnings: a.warnings } : { problem: a.problem, step, warnings: [] };
			if (a.ok) delete seen[r.key];
		} finally {
			staging = false;
			if (pendingReload) {
				pendingReload = false;
				void load();
			}
		}
	}

	const segments = $derived(
		rows
			.filter((r) => r.low !== '')
			.map((r) => ({ kind: r.kind, label: r.label, low: r.low, high: r.high || r.low }))
	);
</script>

<section aria-labelledby="ranges-h">
	<h2 id="ranges-h">Ranges — {network}</h2>
	{#if loaded === 'error'}
		<div class="error" role="alert">The ranges could not be read; reload <button type="button" onclick={load}>Reload</button></div>
	{/if}
	{#if loaded === 'ok'}
	<table>
		<thead><tr><th>Kind</th><th>Low</th><th>High</th><th></th></tr></thead>
		<tbody>
			{#each rows as r (r.key)}
				{@const a = answers[r.key]}
				<tr>
					<td>{r.label}{#if r.step !== null} <span class="muted">staged · step {r.step}</span>{/if}</td>
					<td><input type="text" class="mono" aria-label="{r.label} low" value={inputs[r.key]?.low ?? r.low} oninput={(e) => (inputs[r.key] = { low: e.currentTarget.value, high: inputs[r.key]?.high ?? r.high })} /></td>
					<td><input type="text" class="mono" aria-label="{r.label} high" value={inputs[r.key]?.high ?? r.high} oninput={(e) => (inputs[r.key] = { low: inputs[r.key]?.low ?? r.low, high: e.currentTarget.value })} /></td>
					<td><button type="button" aria-label="Stage {r.label}" disabled={staging || loaded !== 'ok'} onclick={() => go(r)}>Stage</button></td>
				</tr>
				{#if a}
					<tr>
						<td colspan="4">
							{#if a.problem}
								{#if a.problem.status === 412}
									<div class="error" role="alert">The draft changed elsewhere — reload <button type="button" onclick={load}>Reload</button></div>
								{:else}
									{@const e = stepErrors(a.problem, a.step)}
									{#each e.own as o}<div class="error" role="alert">{o.message}</div>{/each}
									{#each e.other as o}<div class="error" role="alert">step {o.n} of the batch: {o.message}</div>{/each}
									{#if !e.own.length && !e.other.length}<div class="error" role="alert">{a.problem.title ?? `Error ${a.problem.status}`}</div>{/if}
								{/if}
							{:else if a.warnings.length}
								<ul class="warn">{#each a.warnings as w}<li>{w.check}: {w.message}</li>{/each}</ul>
							{/if}
						</td>
					</tr>
				{/if}
			{/each}
		</tbody>
	</table>
	{/if}
	<RangeStrip {network} {segments} />
</section>
