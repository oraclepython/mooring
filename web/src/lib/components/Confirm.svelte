<script lang="ts">
	let { message, confirmLabel = 'Confirm', onconfirm, oncancel }: { message: string; confirmLabel?: string; onconfirm: () => void; oncancel: () => void } = $props();
</script>

<div class="overlay" role="dialog" aria-modal="true" aria-label={message}>
	<div class="dialog">
		<p>{message}</p>
		<button class="primary" onclick={onconfirm}>{confirmLabel}</button>
		<button onclick={oncancel}>Cancel</button>
	</div>
</div>
