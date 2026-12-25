<script lang="ts">
	let { count, onshow }: { count: number; onshow: () => void } = $props();
</script>

{#if count > 0}
	<p role="status">{count} new <button type="button" onclick={onshow}>Go to the newest</button></p>
{/if}
