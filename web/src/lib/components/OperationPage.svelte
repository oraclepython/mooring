<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import { entityCall } from '../api/entity';
	import { entityRoute } from '../api/paths';
	import { listFrom } from '../listquery';
	import { KIND_WORDS, LIST_FILTERS, STATUS_TONES, STATUS_WORDS } from '../operationwords';
	import { onDns, onOpen, onOperationEvent } from '../stores/drift';
	import type { components } from '../api/schema';
	import BatchReport from './BatchReport.svelte';
	import Confirm from './Confirm.svelte';
	import DeploymentOperation from './DeploymentOperation.svelte';
	import OperationStages from './OperationStages.svelte';
	import ProblemList from './ProblemList.svelte';
	import StatusChip from './StatusChip.svelte';

	type Schemas = components['schemas'];
	type View = Schemas['ChangeSetOperationDetail'];
	type Operation = Schemas['OperationDetail'];
	type Action = View['actions'][number];

	const NEEDS: Partial<Record<NonNullable<View['reason']>, string>> = {
		not_deployed: 'Mooring stopped before the deployment began. The change is in the draft; nothing was deployed.',
		interrupted: 'The deployment did not end cleanly. Check the live file and dhcpd before anything else.'
	};
	const CLOSED: Partial<Record<NonNullable<View['reason']>, string>> = {
		deployed_otherwise: 'The draft that held it was deployed.',
		discarded: 'Discarded.',
		discarded_otherwise: 'The draft was reset or replaced.',
		acknowledged: 'Checked by a person.'
	};
	// who asked, by the way they came in; the id is not for reading
	const BY: Record<string, string> = { session: 'Web page', bearer: 'API token' };
	const LABELS: Record<Action, string> = { deploy: 'Deploy', discard: 'Discard', acknowledge: 'I have checked it' };
	// the answers that are asked about before they are sent
	const QUESTIONS: Partial<Record<Action, string>> = {
		deploy: 'Deploy the staged change set now? dhcpd restarts.',
		discard: 'Discard the staged change set? The draft goes back to what is deployed.'
	};

	let { id }: { id: string } = $props();
	let op = $state<Operation | null>(null);
	let problem = $state<Problem | null>(null);
	let refused = $state<Problem | null>(null);
	let gone = $state(false); // the read answered 404
	let busy = $state(false);
	let asking = $state<Action | null>(null);
	let changes = $state(0); // bumped to read again

	const change = $derived(op?.kind === 'change-set' ? op : null);
	const records = $derived(op?.kind === 'dns-records' ? op : null);
	const deployment = $derived(op?.kind === 'deployment' ? op : null);
	const who = $derived(change ?? deployment);
	const answer = $derived(op?.kind === 'change-set' || op?.kind === 'batch' ? op.answer : undefined);
	const listHref = $derived('/operations/activity' + listFrom(page.url, LIST_FILTERS, $mooring?.settings.page_size ?? 25));
	const title = $derived(op?.title ?? 'Operation');

	// Only the latest read applies; a slower, older answer is dropped.
	let seq = 0;
	$effect(() => {
		void changes;
		const mine = ++seq;
		void answered(api.GET('/v1/operations/{id}', { params: { path: { id } } }), noRead).then(({ data, response, error }) => {
			if (mine !== seq) return;
			gone = response.status === 404;
			problem = gone ? null : problemOf(response, error);
			if (gone) op = null;
			else if (data) op = data;
		});
	});

	onMount(() => {
		const offs = [
			onOperationEvent((e) => e.id === id && changes++),
			onDns(() => op?.status === 'running' && changes++),
			onOpen(() => changes++)
		];
		return () => offs.forEach((off) => off());
	});

	// The host of DNS records work is linked only while its reservation is there.
	const hostId = $derived(records?.host.id ?? '');
	let hostThere = $state(false);
	$effect(() => {
		const h = hostId;
		hostThere = false;
		if (!entityRoute(h)) return;
		void entityCall('GET', `/v1/reservations/${h}`).then(({ response }) => {
			if (h === hostId) hostThere = response.ok;
		});
	});

	async function resolve(action: Schemas['ResolveRequest']['action']) {
		asking = null;
		if (busy) return;
		busy = true;
		refused = null;
		const { response, error } = await answered(api.POST('/v1/operations/{id}/resolve', { params: { path: { id } }, body: { action } }));
		refused = problemOf(response, error);
		busy = false;
		changes++; // whatever the answer, show the operation as it is now
	}
</script>

<nav class="crumb" aria-label="Path"><a href={listHref}>Activity</a> › {op ? title : id}</nav>
<div class="head">
	<h1>{title}</h1>
	{#if op}<StatusChip tone={STATUS_TONES[op.status]}>{STATUS_WORDS[op.status]}</StatusChip>{/if}
</div>
<ProblemList {problem} />
<ProblemList problem={refused} />
{#if gone}
	<p>Removed by retention, or never existed.</p>
	<p><a href={listHref}>All activity</a></p>
{/if}
{#if op}
	<dl>
		<dt>Kind</dt><dd>{KIND_WORDS[op.kind]}</dd>
		<dt>Started</dt><dd>{fmtTime(op.created, $mooring)}</dd>
		{#if op.finished}<dt>Ended</dt><dd>{fmtTime(op.finished, $mooring)}</dd>{/if}
		{#if who?.via}<dt>By</dt><dd title={who.actor}>{BY[who.via] ?? who.via}</dd>{/if}
	</dl>
{/if}

{#if change}
	<OperationStages status={change.status} stage={change.stage} reason={change.reason} />
	{#if change.status === 'needs_attention'}
		<section class="needs">
			<p>{(change.reason && NEEDS[change.reason]) ?? ''}</p>
			{#if change.reason === 'interrupted'}<p><a href="/operations/drift">Drift page</a></p>{/if}
			<div class="answers">
				{#each change.actions as a (a)}
					<button class:primary={a !== 'discard'} class:danger={a === 'discard'} disabled={busy} onclick={() => (QUESTIONS[a] ? (asking = a) : resolve(a))}>{LABELS[a]}</button>
				{/each}
			</div>
		</section>
	{:else if change.reason && CLOSED[change.reason]}
		<p>{CLOSED[change.reason]}</p>
	{/if}
	<p class="links">
		{#if change.deployment}<a href={`/operations/deployments/${encodeURIComponent(change.deployment)}/details`}>Deployment</a>{/if}
		{#if change.status === 'failed' || change.status === 'needs_attention'}<a href="/operations/draft/diff">Draft</a>{/if}
	</p>
	{#if change.problem || change.problems.length}
		<div class="problems">
			{#if change.problem}<p>{change.problem.message}</p>{/if}
			{#if change.problems.length}<pre>{change.problems.join('\n')}</pre>{/if}
		</div>
	{/if}
	{#if change.stage === 'dns'}
		<h2>DNS records</h2>
		<dl>
			<dt>Zones</dt><dd>{change.dns.zones.join(', ') || 'No zone changed.'}</dd>
			{@render waitingAndLeft(change.dns, change.status === 'running')}
		</dl>
	{/if}
{/if}

{#if deployment}
	<DeploymentOperation op={deployment} {busy} onanswer={resolve} />
{/if}

{#if records}
	<dl>
		<dt>Host</dt>
		<dd>{#if hostThere}<a href={entityRoute(records.host.id)}>{records.host.name}</a>{:else}{records.host.name}{/if}</dd>
		<dt>Action</dt><dd>{records.action === 'remove' ? 'Remove' : records.action === 'restore' ? 'Restore' : ''}</dd>
		<!-- the API lists the zones of the waiting jobs only -->
		<dt>Zones</dt><dd>{records.dns.zones.join(', ') || (records.dns.waiting ? 'None listed: no waiting job is for a whole zone.' : 'None listed: every job has ended.')}</dd>
		{@render waitingAndLeft(records.dns, records.status === 'running')}
	</dl>
{/if}

{#snippet waitingAndLeft(dns: { waiting: number; left: string[] }, running: boolean)}
	<dt>Jobs</dt><dd>{dns.waiting} {dns.waiting === 1 ? 'job' : 'jobs'} waiting</dd>
	<!-- what is left is known only once it has ended -->
	{#if !running}
		<dt>Records left</dt>
		<dd>{#if dns.left.length}<ul>{#each dns.left as r}<li><code>{r}</code></li>{/each}</ul>{:else}None{/if}</dd>
	{/if}
{/snippet}

{#if answer}
	<h2>Staged batch</h2>
	<ul>{#each answer.results ?? [] as r}<li>{r.summary}</li>{/each}</ul>
	<BatchReport warnings={answer.warnings} effects={answer.effects} />
{/if}

{#if asking}
	{@const a = asking}
	<Confirm message={QUESTIONS[a] ?? ''} confirmLabel={LABELS[a]} onconfirm={() => resolve(a)} oncancel={() => (asking = null)} />
{/if}

<style>
	.crumb { color: var(--muted); }
	.head, .answers, .links { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; }
	h1 { min-width: 0; overflow-wrap: anywhere; }
	dd, li { overflow-wrap: anywhere; }
</style>
