<script lang="ts">
	import { cancelStep, finishStep, type Step } from '../stepedit';
	import type { BatchOp } from '../stores/batch';
	let { step, op, disabled = false }: { step: Step; op: () => BatchOp; disabled?: boolean } = $props();
</script>

<button class="primary" type="button" {disabled} onclick={() => finishStep(step, op())}>Update step</button>
<button type="button" onclick={() => cancelStep()}>Cancel</button>
