<script lang="ts">
	import { page } from '$app/state';
	import { mooring } from '../../../../lib/stores/mooring';
	import { fmtTime } from '../../../../lib/time';
	import { api, problemOf, type Problem } from '../../../../lib/api/client';
	import { refreshDrift } from '../../../../lib/stores/drift';
	import { draftEtag } from '../../../../lib/api/etag';
	import type { components } from '../../../../lib/api/schema';
	import Confirm from '../../../../lib/components/Confirm.svelte';
	import DeployResult from '../../../../lib/components/DeployResult.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';

	type Deployment = components['schemas']['Deployment'];
	const id = $derived(page.params.id ?? '');
	let dep = $state<Deployment | null>(null);
	let problem = $state<Problem | null>(null);
	let gone = $state(false); // the read answered 404
	let confirming = $state(false);
	let pending = false;
	let busy = $state(false);
	let result = $state<Deployment | null>(null);
	let failure = $state<Problem | null>(null);
	let lost = $state(false);

	$effect(() => {
		const i = id;
		void api.GET('/v1/deployments/{id}', { params: { path: { id: i } } }).then(({ data, response, error }) => {
			if (data) dep = data;
			else if (response.status === 404) gone = true;
			else problem = problemOf(response, error);
		});
	});

	async function restore() {
		confirming = false;
		if (pending) return;
		pending = true;
		busy = true;
		const etag = await draftEtag(); // a failed read is a normal problem, not a lost answer
		if (!etag) {
			failure = { status: 0, title: 'The draft ETag could not be read' };
			busy = false;
			pending = false;
			return;
		}
		try {
			const { data, response, error } = await api.POST('/v1/deployments/{id}/restore', {
				params: { path: { id }, header: { 'If-Match': etag } }
			});
			if (data && response.status === 201) {
				result = data;
				void refreshDrift();
			}
			else failure = problemOf(response, error);
		} catch {
			lost = true; // answer lost: the restore may have run; stay locked
			return;
		}
		busy = false;
		pending = false;
	}
	// back clears a failure that was not a lost answer and re-enables Restore (the next restore reads a fresh ETag).
	function back() {
		failure = null;
		busy = false;
		pending = false;
	}
</script>

<h1>Deployment <code>{id}</code></h1>
<ProblemList {problem} />
{#if gone}
	<p>Removed by retention, or never existed.</p>
	<p><a href="/operations/deployments">All deployments</a></p>
{/if}
{#if dep}
	<dl>
		<dt>Status</dt><dd>{dep.status}{#if dep.record_only} (record only){/if}</dd>
		<dt>Revision</dt><dd><code>{dep.revision_id}</code></dd>
		<dt>Started</dt><dd>{fmtTime(dep.started, $mooring)}</dd>
		{#if dep.finished}<dt>Finished</dt><dd>{fmtTime(dep.finished, $mooring)}</dd>{/if}
		<dt>Backup</dt><dd><code>{dep.backup ?? ''}</code></dd>
		<dt>Rendered SHA-256</dt><dd><code>{dep.rendered_sha256}</code></dd>
	</dl>
	{#if dep.problems.length}<div class="problems"><pre>{dep.problems.join('\n')}</pre></div>{/if}
	<button disabled={busy || lost} onclick={() => (confirming = true)}>Restore</button>
{/if}
{#if confirming}
	<Confirm message={`Restore the state deployment ${id} installed? This deploys it again.`} onconfirm={restore} oncancel={() => (confirming = false)} />
{/if}
<DeployResult deployment={result} problem={failure} {lost} />
{#if failure && !lost}<button onclick={back}>Back</button>{/if}
