<script lang="ts">
	import { onMount } from 'svelte';
	let { message, confirmLabel = 'Confirm', onconfirm, oncancel }: { message: string; confirmLabel?: string; onconfirm: () => void; oncancel: () => void } = $props();
	let cancel: HTMLButtonElement;
	onMount(() => {
		const before = document.activeElement as HTMLElement | null;
		cancel.focus();
		return () => {
			if (before && before.isConnected) before.focus();
		};
	});
</script>

<div class="overlay" role="dialog" tabindex="-1" aria-modal="true" aria-label={message} onkeydown={(e) => e.key === 'Escape' && oncancel()}>
	<div class="dialog">
		<p>{message}</p>
		<button class="primary" onclick={onconfirm}>{confirmLabel}</button>
		<button bind:this={cancel} onclick={oncancel}>Cancel</button>
	</div>
</div>
