<script lang="ts">
	import RangesPanel from './RangesPanel.svelte';
	import AddressGrid from './AddressGrid.svelte';
	import LeasesView from './LeasesView.svelte';

	let { subnetId, network }: { subnetId: string; network: string } = $props();
	let gridRevision = $state<'draft' | 'deployed'>('draft');
	let selectedLease = $state<string | null>(null);
	let leaseReloads = $state(0);
</script>

{#if network.includes('/')}<RangesPanel {subnetId} {network} />{/if}
<AddressGrid {subnetId} bind:revision={gridRevision} onselectlease={(l) => (selectedLease = l)} onsynced={() => leaseReloads++} />
<LeasesView {subnetId} selected={selectedLease} reloads={leaseReloads} />
