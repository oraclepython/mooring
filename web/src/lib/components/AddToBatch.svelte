<script lang="ts">
	import { batch, type BatchOp } from '../stores/batch';
	import { stage } from '../stage';
	import type { Problem } from '../api/client';
	import ProblemList from './ProblemList.svelte';
	let { op, label, disabled = false, onadded }: { op: () => BatchOp; label?: string; disabled?: boolean; onadded?: () => void } = $props();
	let added = $state(false);
	let busy = $state(false);
	let problem = $state<Problem | null>(null);
	let warnings = $state<{ check: string; message: string }[]>([]);
	let last: string | null = null;

	// One click per form state: an identical op is not queued twice. A new op is queued only after the backend's Stage check accepts it.
	async function click() {
		const o = op();
		const j = JSON.stringify(o);
		if (j === last) {
			added = true;
			onadded?.();
			return;
		}
		busy = true;
		problem = null;
		warnings = [];
		const ans = await stage(o);
		busy = false;
		if (ans.ok) {
			last = j;
			added = true;
			warnings = ans.warnings;
			onadded?.();
		} else {
			problem = ans.problem;
		}
	}
</script>

<button type="button" aria-label={label} disabled={disabled || busy} onclick={click}>{busy ? 'Checking…' : added ? `Added (${$batch.length} in batch)` : 'Add to batch'}</button>
{#if warnings.length}
	<ul class="warn">
		{#each warnings as w}
			<li>{w.check}: {w.message}</li>
		{/each}
	</ul>
{/if}
<ProblemList {problem} />
