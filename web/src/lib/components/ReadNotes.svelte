<script lang="ts">
	// What a reader of the file or the difference must know about it.
	let { status, exact = true, secretChanged = false }: { status: string; exact?: boolean; secretChanged?: boolean } = $props();
</script>

{#if status === 'running'}<p>This deployment is still running: this is the file it is installing. Reload the page when it has finished.</p>
{:else if status === 'interrupted'}<p>This deployment was interrupted: this is the file it was installing, which may or may not have become dhcpd.conf.</p>
{:else if status !== 'applied'}<p>This deployment was not applied: this is the file it would have installed.</p>{/if}
{#if !exact}<p>Written again from the stored configuration; the layout can differ from the file installed then.</p>{/if}
{#if secretChanged}<p>A key's secret differs; it is not shown.</p>{/if}
