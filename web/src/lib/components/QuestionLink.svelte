<script lang="ts">
	// The way from a refusal, or an end, to the deployment that waits for an answer.
	let { id }: { id?: string } = $props();
</script>

{#if id}<p><a href={`/operations/activity/${encodeURIComponent(id)}`}>Open the question</a></p>{/if}
