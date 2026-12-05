<script lang="ts">
	import { cancelStep, finishStep, type Step } from '../stepedit';
	import type { Problem } from '../api/client';
	import type { BatchOp } from '../stores/batch';
	import ProblemList from './ProblemList.svelte';
	let { step, op, disabled = false }: { step: Step; op: () => BatchOp; disabled?: boolean } = $props();
	let busy = $state(false);
	let problem = $state<Problem | null>(null);
	async function update() {
		busy = true;
		problem = null;
		problem = await finishStep(step, op());
		busy = false;
	}
</script>

<button class="primary" type="button" disabled={disabled || busy} onclick={update}>Update step</button>
<button type="button" onclick={() => cancelStep()}>Cancel</button>
<ProblemList {problem} />
