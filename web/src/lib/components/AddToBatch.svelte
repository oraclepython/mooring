<script lang="ts">
	import { batch, queue, type BatchOp } from '../stores/batch';
	let { op, label, disabled = false, onadded }: { op: () => BatchOp; label?: string; disabled?: boolean; onadded?: () => void } = $props();
	let added = $state(false);
	let last: string | null = null;

	// One click per form state: an identical op is not queued twice.
	function click() {
		const o = op();
		const j = JSON.stringify(o);
		if (j !== last) {
			queue(o);
			last = j;
		}
		added = true;
		onadded?.();
	}
</script>

<button type="button" aria-label={label} {disabled} onclick={click}>{added ? `Added (${$batch.length} in batch)` : 'Add to batch'}</button>
