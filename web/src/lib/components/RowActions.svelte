<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { BatchOp } from '../stores/batch';
	import AddToBatch from './AddToBatch.svelte';
	// The one place that draws the buttons of an item: Edit, Delete… and Add delete to batch, in this order.
	let {
		what,
		onedit,
		ondelete,
		queue,
		disabled = false,
		deleting = false,
		ifMatch,
		onreload,
		onadded,
		opens,
		children
	}: {
		/** the item, for a screen reader; not shown, the buttons stand beside it */
		what?: string;
		onedit?: () => void;
		/** asks first; the caller shows the dialog */
		ondelete?: () => void;
		/** the op that deletes the item */
		queue?: () => BatchOp;
		disabled?: boolean;
		/** true while the delete runs */
		deleting?: boolean;
		ifMatch?: string;
		onreload?: () => void;
		onadded?: () => void;
		/** marks Edit as the button the focus returns to */
		opens?: string;
		/** more buttons of this item, before the common ones so that those stay in line */
		children?: Snippet;
	} = $props();
</script>

<div class="buttons rowactions">
	{@render children?.()}
	{#if onedit}<button type="button" data-opens={opens} aria-label={what ? `Edit ${what}` : undefined} {disabled} onclick={onedit}>Edit</button>{/if}
	{#if ondelete}<button type="button" class="danger" aria-label={what ? `Delete ${what}` : undefined} disabled={disabled || deleting} onclick={ondelete}>Delete…</button>{/if}
	{#if queue}<AddToBatch label="Add delete to batch" about={what} op={queue} {disabled} {ifMatch} {onreload} {onadded} />{/if}
</div>
