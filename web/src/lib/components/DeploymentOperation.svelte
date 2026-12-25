<script lang="ts">
	import { onMount } from 'svelte';
	import { api, answered, noRead } from '../api/client';
	import { onDeployResultEvent, onDeployStepEvent } from '../stores/drift';
	import { mergeSteps, type ResultEvent, type Step } from '../stores/operations';
	import type { components } from '../api/schema';
	import Confirm from './Confirm.svelte';
	import DeployResult from './DeployResult.svelte';
	import OperationSteps from './OperationSteps.svelte';

	type View = components['schemas']['DeploymentOperationDetail'];
	type Action = View['actions'][number];

	const WHY: Record<NonNullable<View['reason']>, string> = {
		not_loaded: 'The file is in place, but dhcpd does not run on it.',
		other_file: 'dhcpd.conf is neither the file from before nor the new one. Somebody changed it.',
		unreadable: 'dhcpd.conf could not be read.',
		helper_silent: 'The helper does not answer, so Mooring cannot tell whether dhcpd runs. It looks again when dhcpd or the helper is back.',
		not_recorded: 'dhcpd runs on the file, but Mooring could not store that.'
	};
	const QUESTIONS: Record<Action, string> = {
		finish: 'dhcpd is restarted on the file that is live now. DHCP is not served for a few seconds. Go on?',
		put_back: 'The file from before this deployment replaces dhcpd.conf, and dhcpd restarts. Your draft is kept. Go on?',
		acknowledge: 'Mooring asks no more and keeps the deployment as interrupted. The drift page shows what differs. Go on?'
	};
	// the line Mooring adds to a row that newer work closed
	const OVERTAKEN = 'something else was deployed or adopted since';

	let { op, busy, onanswer }: { op: View; busy: boolean; onanswer: (a: Action) => void } = $props();
	let asking = $state<Action | null>(null);
	let live = $state<Step[]>([]);
	let outcome = $state<ResultEvent | null>(null);
	let closed = $state(''); // how a cancelled question was closed; '' until the row is read

	const labels = $derived<Record<Action, string>>({
		finish: op.mode === 'restore' ? 'Finish the restore' : 'Finish the deployment',
		put_back: 'Put the old file back',
		acknowledge: 'I have dealt with it'
	});
	const needs = $derived(op.status === 'needs_attention');
	const working = $derived(!!op.answering);
	const steps = $derived(mergeSteps(op.steps, live));
	const success = $derived(
		outcome?.http_status === 200 ? 'The old file is back; dhcpd runs on it.' : outcome?.http_status === 201 ? 'Applied; dhcpd runs on the file.' : ''
	);
	// this page is the question, so its problem carries no link to it
	const failure = $derived(
		outcome && !success ? { ...(outcome.body as object), status: outcome.http_status, operation: undefined } : null
	);

	const cancelled = $derived(op.status === 'cancelled' ? op.deployment : '');
	$effect(() => {
		const id = cancelled;
		closed = '';
		if (!id) return;
		void answered(api.GET('/v1/deployments/{id}', { params: { path: { id } } }), noRead).then(({ data }) => {
			closed = data?.problems.some((p) => p.includes(OVERTAKEN)) ? `Closed without an answer: ${OVERTAKEN}.` : 'Closed by hand.';
		});
	});

	onMount(() => {
		const offs = [
			onDeployStepEvent((e) => e.id === op.id && (live = mergeSteps(live, [{ step: e.step, state: e.state, at: e.at }]))),
			onDeployResultEvent((e) => e.id === op.id && (outcome = e))
		];
		return () => offs.forEach((off) => off());
	});

	function answer(a: Action) {
		asking = null;
		outcome = null;
		onanswer(a);
	}
</script>

{#if steps.length}<OperationSteps {steps} />{/if}
{#if needs}
	<section>
		{#if op.reason}<p>{WHY[op.reason]}</p>{/if}
		<div class="answers">
			{#each op.actions as a (a)}
				<button class:primary={a === 'finish'} class:danger={a === 'put_back'} disabled={busy || working} onclick={() => (asking = a)}>{labels[a]}</button>
			{/each}
			{#if working}<span role="status">Working…</span>{/if}
		</div>
	</section>
{:else if closed}
	<p>{closed}</p>
{/if}
{#if success}<p class="ok" role="status">{success}</p>{/if}
<DeployResult problem={failure} />
<p class="links">
	{#if op.deployment_status}<a href={`/operations/deployments/${encodeURIComponent(op.deployment)}/details`}>Deployment</a>{/if}
	{#if needs}<a href="/operations/drift">Drift page</a>{/if}
</p>
<!-- a refused end already lists them -->
{#if op.problems.length && !failure}<div class="problems"><pre>{op.problems.join('\n')}</pre></div>{/if}

{#if asking}
	{@const a = asking}
	<Confirm message={QUESTIONS[a]} confirmLabel={labels[a]} onconfirm={() => answer(a)} oncancel={() => (asking = null)} />
{/if}

<style>
	.answers, .links { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; }
	.ok { background: var(--ok-bg); color: var(--ok-text); padding: 8px 12px; border-radius: 6px; }
	pre { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
