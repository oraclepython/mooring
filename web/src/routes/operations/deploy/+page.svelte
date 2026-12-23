<script lang="ts">
	import Subject from '../../../lib/components/Subject.svelte';
	import { answered, api, noRead, problemOf, type Problem } from '../../../lib/api/client';
	import { refreshDrift } from '../../../lib/stores/drift';
	import { afterNavigate, goto } from '$app/navigation';
	import { onMount, untrack } from 'svelte';
	import { get } from 'svelte/store';
	import { draft, draftKey, refreshDraft } from '../../../lib/stores/draft';
	import { loadOperation, operation, startOperation } from '../../../lib/stores/operations';
	import OperationSteps from '../../../lib/components/OperationSteps.svelte';
	import LogPane from '../../../lib/components/LogPane.svelte';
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
	/** the ETag of the draft whose diff is on screen: the one Deploy now sends */
	let reviewed: string | null = null;
	/** the draft (store key) this page shows, or the one the shown result was about */
	let shownKey = '';
	let loading = false;
	let ready = $state(false);
	let moved = $state(false);

	// Before the effect below: it must not take up a result left from an earlier visit.
	onMount(() => open(new URLSearchParams(location.search).get('op')));

	// The console shows the open deployment operation; its result ends the run.
	const running = $derived($operation?.kind === 'deployment' ? $operation : null);
	$effect(() => {
		const r = running?.result;
		if (!r || deployment || failure) return;
		if (r.http_status === 201) {
			deployment = r.body as Deployment;
			void refreshDrift();
		} else failure = { ...(r.body as object), status: r.http_status } as Problem;
		if (!running.seen) operation.update((o) => o && { ...o, seen: true });
		deploying = false;
		pending = false;
	});

	// What the page shows follows from the URL and the server's state, never from an earlier visit:
	// ?op= names an operation; else a deployment that still runs, or failed unseen; else the draft.
	function open(op: string | null) {
		if (op) {
			if (get(operation)?.id === op && pending) return; // the one just started here
			if (get(operation)?.id !== op) operation.set({ id: op, kind: 'deployment', steps: [] });
			clearResult();
			deploying = true;
			pending = true;
			if (!get(operation)?.result) void loadOperation(op, 'deployment');
			return;
		}
		if (pending) return; // a request or a run is open: keep its console
		const o = get(operation);
		const failed = o?.result && o.result.http_status !== 201;
		if (o?.kind === 'deployment' && (!o.result || (failed && !o.seen))) {
			clearResult();
			deploying = true;
			pending = true;
			return;
		}
		if (o?.kind === 'deployment') operation.set(null);
		clearResult();
		void loadAll();
	}
	function clearResult() {
		failure = null;
		deployment = null;
		lost = false;
		deploying = false;
		pending = false;
		moved = false;
		shownKey = get(draft).key ?? '';
	}
	// The same route again (the draft bar's Deploy, the tab): the page is not mounted anew.
	afterNavigate(({ from, to }) => {
		if (from?.url.pathname === to?.url.pathname) open(to?.url.searchParams.get('op') ?? null);
	});

	// The draft moved, here or anywhere else.
	$effect(() => {
		const { key, changes: n } = $draft;
		if (!key) return;
		untrack(() => {
			if (!shownKey) shownKey = key;
			if (pending || lost || loading) return; // loadAll looks again when it is done
			if (key === shownKey) return;
			if (deployment || failure) {
				if (n === 0) return; // the deployment itself emptied the draft: its result stays
				operation.set(null);
				clearResult();
				void goto('/operations/deploy', { replaceState: true });
			} else moved = changes > 0;
			void loadAll();
		});
	});

	async function loadAll() {
		if (loading) return;
		loading = true;
		let again = false;
		try {
			do {
				if (again && changes > 0) moved = true;
				again = true;
				validation = null;
				loadProblem = null;
				reviewed = null;
				const [d, dr] = await Promise.all([answered(api.GET('/v1/draft/diff'), noRead), refreshDraft()]);
				diffProblem = problemOf(d.response, d.error) ?? problemOf(dr.response, dr.error);
				text = d.data?.text ?? '';
				semantic = d.data?.semantic ?? [];
				warnings = dr.data?.warnings ?? [];
				changes = dr.data?.changes.length ?? 0;
				reviewed = d.response.headers.get('ETag');
				shownKey = dr.data ? draftKey(dr.data) : '';
				ready = true;
				if (!diffProblem && changes === 0) continue;
				// the two reads may stand on both sides of a change
				if (!diffProblem && reviewed && reviewed !== dr.response.headers.get('ETag')) {
					shownKey = '';
					await refreshDraft();
					continue;
				}
				try {
					const v = await api.POST('/v1/draft/validate');
					if (v.data) validation = v.data;
					else loadProblem = problemOf(v.response, v.error);
				} catch {
					loadProblem = { status: 0, title: 'No answer from the API while testing the draft' };
				}
			} while (!diffProblem && !pending && shownKey !== get(draft).key);
		} finally {
			loading = false;
		}
	}

	// back returns to the confirmation after a failure that was not a lost answer, testing the draft again.
	function back() {
		operation.set(null);
		clearResult();
		void goto('/operations/deploy', { replaceState: true });
		void loadAll();
	}

	async function deploy() {
		if (pending) return; // one request per click burst
		pending = true;
		deploying = true;
		moved = false;
		const etag = reviewed; // never a newer draft than the one on screen: the API refuses it (412)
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
			else if (response.status === 412) failure = { status: 412, title: 'The draft changed after you reviewed it; nothing was deployed. Go back to review it again.' };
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
{:else if !running && ready && changes === 0 && !diffProblem}
	<p role="status">Nothing to deploy: the draft has no changes.</p>
{:else if !running}
	{#if moved}<p class="moved" role="status">The draft changed while this page was open; review it again below.</p>{/if}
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
	.moved { color: var(--warn-text); background: var(--warn-bg); padding: 4px 8px; border-radius: 3px; }
	.ok-line { color: var(--ok-text); }
	pre { font-family: ui-monospace, monospace; margin: 4px 0 0; white-space: pre-wrap; }
</style>
