<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import { draftEtag } from '../../lib/api/etag';
	import type { components } from '../../lib/api/schema';
	import Confirm from '../../lib/components/Confirm.svelte';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	let drift = $state<components['schemas']['Drift'] | null>(null);
	let problem = $state<Problem | null>(null);
	let confirming = $state(false);
	let answer = $state('');

	$effect(() => {
		void api.GET('/v1/drift').then(({ data, response, error }) => {
			if (data) drift = data;
			else problem = problemOf(response, error);
		});
	});

	async function reconcile() {
		confirming = false;
		problem = null;
		const etag = await draftEtag();
		if (!etag) {
			problem = { status: 0, title: 'The draft ETag could not be read' };
			return;
		}
		const { data, response, error } = await api.POST('/v1/reconcile', { params: { header: { 'If-Match': etag } } });
		problem = problemOf(response, error);
		if (data) answer = (data as { changed?: boolean }).changed ? 'Recorded: the live file is the new base.' : 'No drift: nothing recorded.';
	}
</script>

<h1>Drift</h1>
<ProblemList {problem} />
{#if answer}<p class="ok-line" role="status">{answer}</p>{/if}
{#if drift}
	{#if !drift.drift}
		<p class="ok-line">No drift</p>
	{:else}
		<p class="error">The live file differs from the last deployed revision.</p>
		{#if drift.parse_error}<p class="error">Live file does not parse: {drift.parse_error}</p>{/if}
		<ul class="mono">
			{#each drift.semantic_diff as d}<li>{Object.entries(d).map(([k, v]) => `${k}: ${v}`).join(' · ')}</li>{/each}
		</ul>
		<button onclick={() => (confirming = true)}>Reconcile</button>
	{/if}
	<dl>
		<dt>Live SHA-256</dt><dd><code>{drift.live_sha256}</code></dd>
		<dt>Deployed SHA-256</dt><dd><code>{drift.deployed_sha256}</code></dd>
	</dl>
{/if}
{#if confirming}
	<Confirm message="Record the live file as the new base? Nothing is deployed." onconfirm={reconcile} oncancel={() => (confirming = false)} />
{/if}

<style>
	.ok-line { color: var(--ok-text); }
	.mono { font-family: ui-monospace, monospace; }
</style>
