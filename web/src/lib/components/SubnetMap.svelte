<script lang="ts">
	import { tick } from 'svelte';
	import RangesPanel from './RangesPanel.svelte';
	import AddressGrid from './AddressGrid.svelte';
	import LeasesView from './LeasesView.svelte';

	let { subnetId, network, usage }: { subnetId: string; network: string; usage?: { size?: number; pool?: number; reserved?: number; leased?: number } } = $props();
	let gridRevision = $state<'draft' | 'deployed'>('draft');
	let selectedLease = $state<string | null>(null);
	let leaseReloads = $state(0);
</script>

{#if network.includes('/')}<RangesPanel {subnetId} {network} />{/if}
<AddressGrid {subnetId} {usage} bind:revision={gridRevision} onselectlease={(l) => { selectedLease = null; void tick().then(() => (selectedLease = l)); }} onsynced={() => leaseReloads++} />
<LeasesView {subnetId} selected={selectedLease} reloads={leaseReloads} />
