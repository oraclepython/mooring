<script lang="ts">
	import { batch, queue, type BatchOp } from '../stores/batch';
	let { op, label }: { op: () => BatchOp; label?: string } = $props();
	let added = $state(false);
</script>

<button type="button" aria-label={label} onclick={() => { queue(op()); added = true; }}>{added ? `Added (${$batch.length} in batch)` : 'Add to batch'}</button>
