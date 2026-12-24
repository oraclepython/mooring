<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	let { message, confirmLabel = 'Confirm', disabled = false, children, onconfirm, oncancel }: { message: string; confirmLabel?: string; disabled?: boolean; children?: Snippet; onconfirm: () => void; oncancel: () => void } = $props();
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
		{@render children?.()}
		<button class="primary" {disabled} onclick={onconfirm}>{confirmLabel}</button>
		<button bind:this={cancel} onclick={oncancel}>Cancel</button>
	</div>
</div>

<style>
	.dialog { max-width: min(720px, 92vw); max-height: 90vh; overflow: auto; }
</style>
