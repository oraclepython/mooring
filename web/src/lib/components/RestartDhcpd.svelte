<script lang="ts">
	import { api, problemOf } from '../api/client';
	import type { components } from '../api/schema';
	import { lastRestart, refreshDrift } from '../stores/drift';
	import Confirm from './Confirm.svelte';

	type NotReady = components['schemas']['DeployProblem'];

	let confirming = $state(false);
	let running = $state(false);

	async function restart() {
		confirming = false;
		if (running) return;
		running = true;
		lastRestart.set(null);
		try {
			const { data, response, error } = await api.POST('/v1/dhcpd/restart');
			if (data) {
				lastRestart.set({ kind: 'loaded' });
				return;
			}
			const body = (error ?? {}) as NotReady;
			if (response.status === 502 && body.result === 'not_ready') lastRestart.set({ kind: 'not_ready', restarted_at: body.restarted_at, problems: body.problems ?? [] });
			else lastRestart.set({ kind: 'error', problem: problemOf(response, error) ?? { status: response.status } });
		} catch (e) {
			lastRestart.set({ kind: 'error', problem: { status: 0, title: `The restart request failed: ${e instanceof Error ? e.message : String(e)}` } });
		} finally {
			running = false;
			void refreshDrift();
		}
	}
</script>

<span class="restart">
	<button disabled={running} onclick={() => (confirming = true)}>Restart dhcpd</button>
</span>
{#if confirming}
	<Confirm
		message="Restart isc-dhcpd on ns10? DHCP stops for a few seconds and dhcpd loads dhcpd.conf as it is now."
		confirmLabel="Restart"
		onconfirm={restart}
		oncancel={() => (confirming = false)}
	/>
{/if}
