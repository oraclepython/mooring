<script lang="ts">
	import { page } from '$app/state';
	import { AREAS, activeTab, areaOf } from '../areas';
	import Tabs from './Tabs.svelte';
	const area = $derived(AREAS.find((a) => a.key === areaOf(page.url.pathname)));
</script>

{#if area && area.tabs.length}
	<Tabs items={area.tabs} active={activeTab(area, page.url.pathname)} />
{/if}
