<script lang="ts">
	import { api, problemOf } from '../api/client';
	import type { components } from '../api/schema';
	import { lastRestart, refreshDrift } from '../stores/drift';
	import { operation, startOperation } from '../stores/operations';
	import OperationSteps from './OperationSteps.svelte';
	import Confirm from './Confirm.svelte';

	type NotReady = components['schemas']['DeployProblem'];

	let confirming = $state(false);
	let running = $state(false);
	let opId = $state('');
	const op = $derived($operation && $operation.kind === 'restart' && $operation.id === opId ? $operation : null);

	function outcome(status: number, body: unknown): void {
		const b = (body ?? {}) as NotReady;
		if (status === 200) lastRestart.set({ kind: 'loaded' });
		else if (status === 502 && b.result === 'not_ready') lastRestart.set({ kind: 'not_ready', restarted_at: b.restarted_at, problems: b.problems ?? [] });
		else lastRestart.set({ kind: 'error', problem: { ...(b as object), status } });
	}
	$effect(() => {
		const r = op?.result;
		if (!r || !running) return;
		outcome(r.http_status, r.body);
		opId = '';
		running = false;
		void refreshDrift();
	});

	async function restart() {
		confirming = false;
		if (running) return;
		running = true;
		lastRestart.set(null);
		try {
			const { data, response, error } = await api.POST('/v1/dhcpd/restart', { params: { header: { Prefer: 'respond-async' } } });
			if (data && response.status === 202) {
				opId = (data as { id: string }).id;
				startOperation(opId, 'restart');
				return; // deploy-result ends the run
			}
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
			if (!opId) {
				running = false;
				void refreshDrift();
			}
		}
	}
</script>

<span class="restart">
	<button disabled={running} onclick={() => (confirming = true)}>Restart dhcpd</button>
</span>
{#if op}<OperationSteps steps={op.steps} firstAck={op.result?.http_status === 200} />{/if}
{#if confirming}
	<Confirm
		message="Restart isc-dhcpd on ns10? DHCP stops for a few seconds and dhcpd loads dhcpd.conf as it is now."
		confirmLabel="Restart"
		onconfirm={restart}
		oncancel={() => (confirming = false)}
	/>
{/if}
