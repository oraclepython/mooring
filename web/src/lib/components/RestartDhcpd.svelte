<script lang="ts">
	import { api, problemOf, type Problem } from '../api/client';
	import type { components } from '../api/schema';
	import Confirm from './Confirm.svelte';
	import ProblemList from './ProblemList.svelte';

	type NotReady = components['schemas']['DeployProblem'];

	let confirming = $state(false);
	let running = $state(false);
	let loaded = $state(false);
	let notReady = $state<NotReady | null>(null);
	let problem = $state<Problem | null>(null);

	async function restart() {
		confirming = false;
		running = true;
		loaded = false;
		notReady = null;
		problem = null;
		try {
			const { data, response, error } = await api.POST('/v1/dhcpd/restart');
			if (data) {
				loaded = true;
				return;
			}
			const p = problemOf(response, error);
			const body = (error ?? {}) as NotReady;
			if (response.status === 502 && body.result === 'not_ready') notReady = body;
			else problem = p ?? { status: response.status };
		} catch (e) {
			problem = { status: 0, title: `The restart request failed: ${e instanceof Error ? e.message : String(e)}` };
		} finally {
			running = false;
		}
	}
</script>

<span class="restart">
	<button disabled={running} onclick={() => (confirming = true)}>Restart dhcpd</button>
</span>
{#if loaded}<p class="ok-line" role="status">dhcpd restarted and loaded the config.</p>{/if}
{#if notReady}
	<div class="problems" role="alert">
		<p>dhcpd did not come back:</p>
		{#if notReady.restarted_at}<p>Restarted at {new Date(notReady.restarted_at).toLocaleString()}.</p>{/if}
		<ul class="mono">
			{#each notReady.problems ?? [] as line}<li>{line}</li>{/each}
		</ul>
	</div>
{/if}
<ProblemList {problem} />
{#if confirming}
	<Confirm
		message="Restart isc-dhcpd on ns10? DHCP stops for a few seconds and dhcpd loads dhcpd.conf as it is now."
		confirmLabel="Restart"
		onconfirm={restart}
		oncancel={() => (confirming = false)}
	/>
{/if}

<style>
	.ok-line { color: var(--ok-text); }
	.mono { font-family: ui-monospace, monospace; }
</style>
