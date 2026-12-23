<script lang="ts">
	import { answered, api, noRead, problemOf, type Problem } from '../../../../lib/api/client';
	import { untrack } from 'svelte';
	import { draft } from '../../../../lib/stores/draft';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';

	let result = $state<{ ok: boolean; problems: string[] } | null>(null);
	let problem = $state<Problem | null>(null);
	let running = $state(false);

	let asked = 0;
	async function run() {
		const mine = ++asked;
		running = true;
		result = null;
		problem = null;
		const { data, response, error } = await answered(api.POST('/v1/draft/validate'), noRead);
		if (mine !== asked) return; // the draft moved meanwhile: a later test has the say
		if (data) result = data;
		else problem = problemOf(response, error);
		running = false;
	}
	// On opening, and whenever the draft moved, here or elsewhere; an emptied draft is not tested.
	let tested: string | undefined;
	const key = $derived($draft.key);
	$effect(() => {
		const k = key;
		untrack(() => {
			if (tested === '') {
				tested = k; // the first read of the draft: the test on opening covers it
				return;
			}
			const first = tested === undefined;
			tested = k;
			if (first || $draft.changes > 0) void run();
			else {
				asked++;
				running = false;
				result = null;
				problem = null;
			}
		});
	});
</script>

<h1>Test draft</h1>
<button onclick={run} disabled={running}>Run again</button>
{#if $draft.key && $draft.changes === 0}<p class="muted">The draft has no changes.</p>{/if}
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
