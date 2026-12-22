<script lang="ts">
	import { cancelStep, finishStep, type Step } from '../stepedit';
	import type { Problem } from '../api/client';
	import type { BatchOp } from '../stores/batch';
	import ProblemList from './ProblemList.svelte';
	let {
		step,
		op,
		disabled = false,
		ifMatch,
		onreload,
		onbusy
	}: {
		step: Step;
		op: () => BatchOp;
		disabled?: boolean;
		/** the draft ETag the form was read at; absent: the current one */
		ifMatch?: string;
		/** offered when the draft changed since that read */
		onreload?: () => void;
		/** true while the check runs */
		onbusy?: (busy: boolean) => void;
	} = $props();
	let busy = $state(false);
	let problem = $state<Problem | null>(null);
	async function update() {
		const next = op();
		const lock = onbusy;
		busy = true;
		lock?.(true);
		problem = null;
		try {
			problem = await finishStep(step, next, ifMatch);
		} finally {
			busy = false;
			lock?.(false);
		}
	}
</script>

<button class="primary" type="button" disabled={disabled || busy} onclick={update}>Update step</button>
<button type="button" onclick={() => cancelStep()}>Cancel</button>
{#if problem?.status === 412 && onreload}<button type="button" onclick={onreload}>Reload (drops what you typed)</button>{/if}
<ProblemList {problem} />
