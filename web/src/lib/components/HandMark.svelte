<script lang="ts">
	import StatusChip from './StatusChip.svelte';
	import { mooring } from '../stores/mooring';
	import { fmtTime } from '../time';
	let { change, href }: { change: { revision: string; cause: string; at: string } | null | undefined; href?: string } = $props();
	const title = $derived(change ? `Reconciled from a hand edit of dhcpd.conf, revision ${change.revision}, ${fmtTime(change.at, $mooring)}` : '');
</script>

{#if change?.cause === 'reconcile'}
	{#if href}
		<a {href} {title}><StatusChip tone="warn">set by hand</StatusChip></a>
	{:else}
		<span {title}><StatusChip tone="warn">set by hand</StatusChip></span>
	{/if}
{/if}
