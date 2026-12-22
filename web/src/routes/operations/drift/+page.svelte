<script lang="ts">
	import { onMount } from 'svelte';
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { answered, api, noRead, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import { dhcpdLoad, gateWords, onDrift } from '../../../lib/stores/drift';
	import RestartDhcpd from '../../../lib/components/RestartDhcpd.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';

	let mirror = $state<components['schemas']['LeasesMirror'] | null>(null);
	let drift = $state<components['schemas']['Drift'] | null>(null);
	let problem = $state<Problem | null>(null);
	let confirming = $state(false);
	let answer = $state('');
	let identities = $state('');

	let readProblem = $state<Problem | null>(null);
	let busy = $state(false);
	let leasesLost = $state(false);
	let driftSeq = 0;
	// true when the read gave an answer (or was superseded by a later one)
	async function loadDrift(): Promise<boolean> {
		const mine = ++driftSeq;
		const { data, response, error } = await answered(api.GET('/v1/drift'), noRead);
		if (mine !== driftSeq) return true;
		if (data) {
			drift = data;
			dhcpdLoad.set(data.dhcpd);
			readProblem = null;
			return true;
		}
		readProblem = problemOf(response, error);
		return false;
	}
	let leaseSeq = 0;
	async function loadLeases() {
		const mine = ++leaseSeq;
		const { data } = await answered(api.GET('/v1/leases'), noRead);
		if (mine !== leaseSeq) return;
		if (data && Array.isArray(data.findings)) {
			mirror = data;
			leasesLost = false;
		} else leasesLost = true;
	}
	function loadAll() {
		void loadDrift();
		void loadLeases();
	}
	$effect(() => {
		loadAll();
	});
	onMount(() => onDrift(loadAll));

	const countLine = (code: string, n: number) =>
		`${code}: ${n}${code === 'W-id-missing' ? ' (expected before the first deployment that writes markers)' : ''}`;

	async function reconcile() {
		confirming = false;
		if (busy) return;
		busy = true;
		try {
			problem = null;
			const etag = await draftEtag();
			if (!etag) {
				problem = { status: 0, title: 'The draft ETag could not be read' };
				return;
			}
			const { data, response, error } = await answered(api.POST('/v1/reconcile', { params: { header: { 'If-Match': etag } } }));
			problem = problemOf(response, error);
			if (data) {
				answer = data.changed ? 'Recorded: the live file is the new base.' : 'No drift: nothing recorded.';
				const n: Record<string, number> = {};
				for (const i of data.identities ?? []) n[i.outcome] = (n[i.outcome] ?? 0) + 1;
				identities = ['kept', 'matched', 'new'].filter((o) => n[o]).map((o) => `${o} ${n[o]}`).join(', ');
				const [ok] = await Promise.all([loadDrift(), loadLeases()]);
				// the alert says why; a stale diff beside an enabled Reconcile would mislead
				if (!ok) drift = null;
			}
		} finally {
			busy = false;
		}
	}
</script>

<h1>Drift</h1>
<ProblemList {problem} />
<ProblemList problem={readProblem} />
{#if answer}<p class="ok-line" role="status">{answer}</p>{/if}
{#if identities}<p role="status">Identities: {identities}</p>{/if}
{#if drift}
	{#if !drift.drift}
		<p class="ok-line">No drift</p>
	{:else}
		<p class="error">The live file differs from the last deployed revision.</p>
		{#if drift.parse_error}<p class="error">Live file does not parse: {drift.parse_error}</p>{/if}
		<ul class="mono">
			{#each drift.semantic_diff as d}<li>{Object.entries(d).map(([k, v]) => `${k}: ${v}`).join(' · ')}</li>{/each}
		</ul>
		<button disabled={busy} onclick={() => (confirming = true)}>Reconcile</button>
	{/if}
	{#each Object.entries(drift.id_counts ?? {}) as [code, n]}
		<p class="id-count">{countLine(code, n)}</p>
	{/each}
	{#if (drift.id_findings ?? []).length}
		<details>
			<summary>Id findings ({drift.id_findings?.length})</summary>
			<ul class="mono">
				{#each drift.id_findings ?? [] as f}<li>{f.code}{#if f.id} · {f.id}{/if}{#if f.line} · line {f.line}{/if}</li>{/each}
			</ul>
		</details>
	{/if}
	<dl>
		<dt>Live SHA-256</dt><dd><code>{drift.live_sha256}</code></dd>
		<dt>Deployed SHA-256</dt><dd><code>{drift.deployed_sha256}</code></dd>
	</dl>
{/if}
{#if $dhcpdLoad}
	<section class="dhcpd">
		<h2>dhcpd</h2>
		<p>State: {$dhcpdLoad.state}</p>
		<p>{$dhcpdLoad.loaded_at ? `Loaded at ${fmtTime($dhcpdLoad.loaded_at, $mooring)}` : 'Loaded at: not known'}</p>
		<p>{$dhcpdLoad.gate?.open ? 'Gate: open' : `Gate: closed (${gateWords[$dhcpdLoad.gate?.reason ?? ''] ?? gateWords.unknown})`}</p>
		<RestartDhcpd />
	</section>
{/if}
{#if mirror}
	<section>
		<h2>Leases</h2>
		<p>{mirror.as_of ? `as of ${fmtTime(mirror.as_of, $mooring)}` : 'no leases read yet'} · dhcpd: {mirror.dhcpd ? (mirror.dhcpd.running ? 'running' : 'stopped') : 'unreachable'}</p>
		{#if mirror.sync?.server_duid}<p class="mono">dhcpd server DUID {mirror.sync.server_duid}</p>{/if}
		{#if mirror.findings.length}
			<ul class="mono">
				{#each mirror.findings as f}<li>{f.code}{#if f.address} · {f.address}{/if}: {f.message}</li>{/each}
			</ul>
		{:else}
			<p class="ok-line">No lease findings</p>
		{/if}
	</section>
{/if}
{#if leasesLost && !mirror}
	<p role="alert">The lease findings could not be read.</p>
{/if}
{#if confirming}
	<Confirm message="Record the live file as the new base? Nothing is deployed." onconfirm={reconcile} oncancel={() => (confirming = false)} />
{/if}

<style>
	.ok-line { color: var(--ok-text); }
	.mono { font-family: ui-monospace, monospace; }
</style>
