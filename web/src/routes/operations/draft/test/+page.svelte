<script lang="ts">
	import { answered, api, noRead, problemOf, type Problem } from '../../../../lib/api/client';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';

	let result = $state<{ ok: boolean; problems: string[] } | null>(null);
	let problem = $state<Problem | null>(null);
	let running = $state(false);

	async function run() {
		running = true;
		result = null;
		problem = null;
		const { data, response, error } = await answered(api.POST('/v1/draft/validate'), noRead);
		if (data) result = data;
		else problem = problemOf(response, error);
		running = false;
	}
	$effect(() => {
		void run();
	});
</script>

<h1>Test draft</h1>
<button onclick={run} disabled={running}>Run again</button>
{#if running}<p>Running dhcpd -t…</p>{/if}
<ProblemList {problem} />
{#if result}
	{#if result.ok}
		<p class="ok-line">dhcpd -t passed</p>
	{:else}
		<div class="problems" role="alert"><strong>dhcpd -t failed</strong><pre>{#each result.problems as l}<span>{l}</span>
{/each}</pre></div>
	{/if}
{/if}

<style>
	.ok-line { color: var(--ok-text); }
	pre { font-family: ui-monospace, monospace; margin: 4px 0 0; }
</style>
