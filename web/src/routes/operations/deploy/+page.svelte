<script lang="ts">
	import Subject from '../../../lib/components/Subject.svelte';
	import { answered, api, noRead, problemOf, type Problem } from '../../../lib/api/client';
	import { refreshDrift } from '../../../lib/stores/drift';
	import { goto } from '$app/navigation';
	import { onMount } from 'svelte';
	import { loadOperation, operation, startOperation } from '../../../lib/stores/operations';
	import OperationSteps from '../../../lib/components/OperationSteps.svelte';
	import LogPane from '../../../lib/components/LogPane.svelte';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import DiffView from '../../../lib/components/DiffView.svelte';
	import DeployResult from '../../../lib/components/DeployResult.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';

	type Deployment = components['schemas']['Deployment'];
	let text = $state('');
	let semantic = $state<components['schemas']['Diff']['semantic']>([]);
	let warnings = $state<components['schemas']['Draft']['warnings']>([]);
	let changes = $state(0);
	let validation = $state<components['schemas']['Validation'] | null>(null);
	let diffProblem = $state<Problem | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let pending = false;
	let deploying = $state(false);
	let deployment = $state<Deployment | null>(null);
	let failure = $state<Problem | null>(null);
	let lost = $state(false);

	// The console shows the open deployment operation; its result ends the run.
	const running = $derived($operation?.kind === 'deployment' ? $operation : null);
	$effect(() => {
		const r = running?.result;
		if (!r || deployment || failure) return;
		if (r.http_status === 201) {
			deployment = r.body as Deployment;
			void refreshDrift();
		} else failure = { ...(r.body as object), status: r.http_status } as Problem;
		deploying = false;
		pending = false;
	});
	onMount(() => {
		const id = new URLSearchParams(location.search).get('op');
		if (id) {
			deploying = true;
			pending = true;
			void loadOperation(id, 'deployment');
		}
	});

	async function loadAll() {
		{
			diffProblem = null;
			const [d, dr] = await Promise.all([answered(api.GET('/v1/draft/diff'), noRead), answered(api.GET('/v1/draft'), noRead)]);
			diffProblem = problemOf(d.response, d.error) ?? problemOf(dr.response, dr.error);
			text = d.data?.text ?? '';
			semantic = d.data?.semantic ?? [];
			warnings = dr.data?.warnings ?? [];
			changes = dr.data?.changes.length ?? 0;
			try {
				const v = await api.POST('/v1/draft/validate');
				if (v.data) validation = v.data;
				else loadProblem = problemOf(v.response, v.error);
			} catch {
				loadProblem = { status: 0, title: 'No answer from the API while testing the draft' };
			}
		}
	}
	$effect(() => {
		void loadAll();
	});

	// back returns to the confirmation after a failure that was not a lost answer, testing the draft again.
	function back() {
		failure = null;
		deployment = null;
		operation.set(null);
		void goto('/operations/deploy', { replaceState: true });
		validation = null;
		loadProblem = null;
		deploying = false;
		pending = false;
		void loadAll();
	}

	async function deploy() {
		if (pending) return; // one request per click burst
		pending = true;
		deploying = true;
		const etag = await draftEtag(); // a failed read is a normal problem, not a lost answer
		if (!etag) {
			failure = { status: 0, title: 'The draft ETag could not be read' };
			deploying = false;
			pending = false;
			return;
		}
		try {
			const { data, response, error } = await api.POST('/v1/deployments', { params: { header: { 'If-Match': etag, Prefer: 'respond-async' } } });
			if (data && response.status === 202) {
				startOperation(data.id, 'deployment');
				void goto('?op=' + encodeURIComponent(data.id), { replaceState: true });
				return; // the console takes over; deploy-result ends the run
			}
			if (data && response.status === 201) {
				deployment = data;
				void refreshDrift();
			}
			else failure = problemOf(response, error);
		} catch {
			// The answer was lost: the deployment may have run. Stay locked.
			lost = true;
			return;
		}
		deploying = false;
		pending = false;
	}
</script>

<h1>Deploy the draft</h1>
{#if running}
	<OperationSteps steps={running.steps} firstAck={running.result?.http_status === 201} />
	<LogPane />
{/if}
{#if deployment || failure || lost}
	<DeployResult {deployment} problem={failure} {lost} />
	{#if !lost}<p><a href="/operations/deployments">Deployments</a></p>{/if}
	{#if failure && !lost}<button onclick={back}>Back</button>{/if}
{:else if !running}
	<ol>
		<li>Review the diff vs deployed ({changes} {changes === 1 ? 'change' : 'changes'}, secrets masked).</li>
		<li>Check the test result.</li>
		<li>Deploy.</li>
	</ol>
	<p>Deploying tests again, backs up the live file, installs, restarts dhcpd and verifies. Rollback is possible from Deployments.</p>
	{#if diffProblem}
		<p role="alert" class="error">The differences or the warnings could not be read; reload before deploying.</p>
		<ProblemList problem={diffProblem} />
	{:else}
		<DiffView {text} {semantic} />
	{/if}
	<ProblemList problem={loadProblem} />
	{#if validation?.findings?.length}
		<div class="problems" role="alert">
			<strong>Errors in the draft</strong>
			<ul>{#each validation.findings as f}<li>{f.check} · <Subject id={f.id} text={f.subject} />: {f.message}</li>{/each}</ul>
		</div>
	{/if}
	{#if validation?.ok}
		<p class="ok-line">dhcpd -t passed</p>
	{:else if validation}
		<div class="problems" role="alert"><strong>dhcpd -t failed</strong><pre>{validation.problems.join('\n')}</pre></div>
	{/if}
	{#if warnings.length}
		<h3>Warnings</h3>
		<ul>{#each warnings as w}<li>{w.check} · <Subject id={w.id} text={w.subject} />: {w.message}</li>{/each}</ul>
	{/if}
	{@const testing = !validation && !loadProblem}
	<button class="deploy" disabled={deploying || !validation?.ok || !!diffProblem} onclick={deploy}>{testing ? 'Testing…' : deploying ? 'Deploying…' : 'Deploy now'}</button>
{/if}

<style>
	.ok-line { color: var(--ok-text); }
	pre { font-family: ui-monospace, monospace; margin: 4px 0 0; white-space: pre-wrap; }
</style>
