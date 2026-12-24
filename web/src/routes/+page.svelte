<script lang="ts">
	import { mooring } from '../lib/stores/mooring';
	import { fmtShort } from '../lib/time';
	import { api, problemOf, type Problem } from '../lib/api/client';
	import type { components } from '../lib/api/schema';
	import Card from '../lib/components/Card.svelte';
	import ProblemList from '../lib/components/ProblemList.svelte';
	import StatusChip from '../lib/components/StatusChip.svelte';
	import { draft } from '../lib/stores/draft';
	import { dhcpdLoad, drift, gateWords } from '../lib/stores/drift';

	type Deployment = components['schemas']['Deployment'];
	type DhcpEvent = components['schemas']['DhcpEvent'];
	const failure = (e: unknown): Problem => ({ status: 0, title: 'The request failed', detail: e instanceof Error ? e.message : String(e) });

	type DnsFinding = components['schemas']['DnsFinding'];
	let findings = $state<DnsFinding[] | null>(null);
	let findingsProblem = $state<Problem | null>(null);
	let stale = $state<number | null>(null);
	let staleProblem = $state<Problem | null>(null);
	let deployments = $state<Deployment[] | null>(null);
	let deploymentsProblem = $state<Problem | null>(null);
	type Subnet = components['schemas']['Subnet'];
	let subnets = $state<Subnet[] | null>(null);
	let subnetTotal = $state(0);
	let subnetsProblem = $state<Problem | null>(null);
	let events = $state<DhcpEvent[] | null>(null);
	let eventsProblem = $state<Problem | null>(null);

	$effect(() => {
		void (async () => {
			try {
				const { data, response, error } = await api.GET('/v1/dns/findings', { params: { query: { open: 'true', limit: 5 } } });
				if (data) findings = data.items;
				else findingsProblem = problemOf(response, error);
			} catch (e) {
				findingsProblem = failure(e);
			}
		})();
		void (async () => {
			try {
				const { data, response, error } = await api.GET('/v1/lifecycle', { params: { query: { state: 'stale' } } });
				if (data) stale = data.counts.stale;
				else staleProblem = problemOf(response, error);
			} catch (e) {
				staleProblem = failure(e);
			}
		})();
		void (async () => {
			try {
				const { data, response, error } = await api.GET('/v1/deployments', { params: { query: { limit: 5 } } });
				if (data) deployments = data.deployments ?? [];
				else deploymentsProblem = problemOf(response, error);
			} catch (e) {
				deploymentsProblem = failure(e);
			}
		})();
		void (async () => {
			try {
				const { data, response, error } = await api.GET('/v1/subnets', { params: { query: { limit: 10 } } });
				if (data) {
					subnets = data.subnets ?? [];
					subnetTotal = data.page?.total ?? 0;
				} else subnetsProblem = problemOf(response, error);
			} catch (e) {
				subnetsProblem = failure(e);
			}
		})();
		void (async () => {
			try {
				const { data, response, error } = await api.GET('/v1/dhcp-events', { params: { query: { limit: 5 } } });
				if (data) events = data.items;
				else eventsProblem = problemOf(response, error);
			} catch (e) {
				eventsProblem = failure(e);
			}
		})();
	});

	const when = (t: string) => fmtShort(t, $mooring);
	const depTone = (s: Deployment['status']) => (s === 'applied' ? 'ok' : s === 'running' ? 'info' : 'error');
	const gate = $derived($dhcpdLoad?.gate);
	const gateReason = $derived(gate && !gate.open ? gate.reason : '');
</script>

<h1>Overview</h1>
<div class="cards">
	<Card title="dhcpd">
		{#if !$dhcpdLoad}
			<StatusChip tone="neutral">unknown</StatusChip>
		{:else if $dhcpdLoad.state === 'not_running'}
			<StatusChip tone="error">not running</StatusChip>
		{:else if $dhcpdLoad.state === 'stale'}
			<StatusChip tone="warn">restart needed</StatusChip>
		{:else if gateReason}
			<StatusChip tone="warn">not ready</StatusChip>
			<p class="hint">{gateWords[gateReason] ?? gateReason}</p>
		{:else if $dhcpdLoad.state === 'loaded'}
			<StatusChip tone="ok">running, config loaded</StatusChip>
		{:else}
			<StatusChip tone="neutral">unknown</StatusChip>
		{/if}
	</Card>
	<Card title="Drift" href="/operations/drift">
		{#if $drift?.kind === 'drift'}
			<StatusChip tone="error">drift</StatusChip>
		{:else if $drift?.kind === 'unparseable'}
			<StatusChip tone="error">unparseable</StatusChip>
		{:else}
			<StatusChip tone="ok">in sync</StatusChip>
		{/if}
	</Card>
	<Card title="Draft" href="/operations/draft/diff">
		{#if $draft.changes === 0}
			<StatusChip tone="neutral">no changes</StatusChip>
		{:else}
			<StatusChip tone="info">{$draft.changes} {$draft.changes === 1 ? 'change' : 'changes'}</StatusChip>
			{#if $draft.warnings > 0}<StatusChip tone="warn">{$draft.warnings} {$draft.warnings === 1 ? 'warning' : 'warnings'}</StatusChip>{/if}
		{/if}
	</Card>
	<Card title="Attention">
		<ProblemList problem={findingsProblem} />
		<ProblemList problem={staleProblem} />
		{#if findings !== null}
			<p><a href="/monitoring/dns">Open DNS findings</a> {#if findings.length === 0}<StatusChip tone="ok">none</StatusChip>{/if}</p>
			{#if findings.length > 0}
				<ul class="findings">
					{#each findings as f (f.id)}<li><StatusChip tone="warn">{f.kind}</StatusChip> <span class="mono">{f.name}</span></li>{/each}
				</ul>
			{/if}
		{/if}
		{#if stale !== null}
			<p><a href="/monitoring/lifecycle">Stale hosts</a> <StatusChip tone={stale > 0 ? 'warn' : 'ok'}>{stale}</StatusChip></p>
		{/if}
	</Card>
</div>
<div class="grid2">
	<Card title="Recent deployments" href="/operations/deployments">
		<ProblemList problem={deploymentsProblem} />
		{#if deployments}
			<table>
				<tbody>
					{#each deployments as d (d.id)}
						<tr><td>{when(d.started)}</td><td><StatusChip tone={depTone(d.status)}>{d.status}</StatusChip></td></tr>
					{:else}
						<tr><td class="hint">No deployments yet.</td></tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</Card>
	<Card title="Latest DHCP events" href="/monitoring/events">
		<ProblemList problem={eventsProblem} />
		{#if events}
			<table>
				<tbody>
					{#each events as e (e.id)}
						<tr><td>{when(e.time)}</td><td>{e.type}</td><td class="mono">{e.ip}</td><td>{e.name}</td></tr>
					{:else}
						<tr><td class="hint">No events yet.</td></tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</Card>
</div>
<div class="usage">
	<Card title="Subnet usage" href="/network/subnets">
		<ProblemList problem={subnetsProblem} />
		{#if subnets}
			<table>
				<tbody>
					{#each subnets as s (s.id)}
						<tr>
							<td class="mono"><a href={`/network/subnets/${s.id}/general`}>{s.network}</a></td>
							<td>{s.usage?.leased ?? 0} leased · {s.usage?.reserved ?? 0} reserved of {s.usage?.size ?? 0}</td>
						</tr>
					{:else}
						<tr><td class="hint">No subnets.</td></tr>
					{/each}
				</tbody>
			</table>
			{#if subnetTotal > 10}<p class="hint">+ {subnetTotal - 10} more</p>{/if}
		{/if}
	</Card>
</div>

<style>
	.usage { margin-top: 12px; }
	.cards { display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; margin-bottom: 12px; }
	.grid2 { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
	.hint { color: var(--muted); font-size: 11px; margin: 4px 0 0; }
	p { margin: 4px 0; }
	table { width: 100%; }
	td { padding: 3px 8px 3px 0; }
	.findings { list-style: none; padding: 0; margin: 4px 0 0; }
	.findings li { padding: 2px 0; }
</style>
