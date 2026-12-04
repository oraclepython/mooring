<script lang="ts">
	import { entityRoute } from '../api/paths';
	let { id, text }: { id?: string | null; text?: string } = $props();
	let href = $derived(entityRoute(id));
</script>

{#if href}<a {href}><code>{text ?? ""}</code></a>{:else}<code>{text ?? ""}</code>{/if}
