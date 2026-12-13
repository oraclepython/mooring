<script lang="ts">
	let { note }: { note: string | undefined } = $props();
</script>

{#if note}<p class="impact">{note}</p>{/if}

<style>
	.impact { color: var(--muted); font-size: 12px; margin: 2px 0 6px; }
</style>
