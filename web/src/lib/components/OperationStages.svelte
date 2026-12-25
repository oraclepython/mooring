<script lang="ts">
	import type { components } from '../api/schema';

	type View = components['schemas']['OperationView'];
	type State = 'waiting' | 'running' | 'done' | 'failed' | 'stopped';
	let { status, stage, reason }: { status: View['status']; stage: View['stage']; reason?: View['reason'] } = $props();

	// Deployed and DNS records; the change set was staged as soon as it exists.
	const after = $derived.by((): [State, State] => {
		switch (status) {
			case 'running':
				return stage === 'dns' ? ['done', 'running'] : [stage === 'deploying' ? 'running' : 'waiting', 'waiting'];
			case 'done':
				// Deployed from the draft page, or checked by a person: its DNS records were not followed.
				return ['done', stage === 'dns' && !reason ? 'done' : 'stopped'];
			case 'failed':
				return stage === 'dns' ? ['done', 'failed'] : ['failed', 'stopped'];
			case 'needs_attention':
				return ['stopped', 'waiting'];
			case 'cancelled':
				return ['stopped', 'stopped'];
		}
	});
	const steps = $derived<[string, State][]>([['Staged', 'done'], ['Deployed', after[0]], ['DNS records', after[1]]]);
</script>

<ol aria-label="Stages">
	{#each steps as [name, state] (name)}
		<li class={state}>{name}: <strong>{state}</strong></li>
	{/each}
</ol>

<style>
	ol { display: flex; flex-wrap: wrap; gap: 8px; list-style: none; padding: 0; }
	li { padding: 4px 10px; border: 1px solid var(--border); border-radius: 6px; }
	.waiting { color: var(--muted); }
	.running { border-color: var(--primary); background: var(--primary-tint); }
	.done { background: var(--ok-bg); color: var(--ok-text); }
	.failed { background: var(--error-bg); color: var(--error); }
	.stopped { background: var(--warn-bg); color: var(--warn-text); }
</style>
