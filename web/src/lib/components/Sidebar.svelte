<script lang="ts">
	import { page } from '$app/state';
	import { batch } from '../stores/batch';

	type Item = { label: string; href: string; ready: boolean } | 'sep';
	const items: Item[] = [
		{ label: 'Global', href: '/global', ready: true },
		{ label: 'Subnets', href: '/subnets', ready: true },
		{ label: 'Reservations', href: '/reservations', ready: true },
		{ label: 'Shared networks', href: '/shared-networks', ready: false },
		{ label: 'Groups', href: '/groups', ready: false },
		{ label: 'Classes', href: '/classes', ready: false },
		{ label: 'Keys · Zones', href: '/keys', ready: true },
		{ label: 'Option defs', href: '/option-defs', ready: true },
		{ label: 'Comments', href: '/comments', ready: true },
		{ label: 'Peers', href: '/peers', ready: false },
		{ label: 'Profile', href: '/profile', ready: false },
		'sep',
		{ label: 'Batch', href: '/batch', ready: true },
		{ label: 'Deployments', href: '/deployments', ready: true },
		{ label: 'Drift', href: '/drift', ready: true },
		{ label: 'Events', href: '/events', ready: true },
		{ label: 'History', href: '/history', ready: true },
		{ label: 'DNS', href: '/dns', ready: true },
		{ label: 'Lifecycle', href: '/lifecycle', ready: true }
	];
</script>

<nav class="side">
	{#each items as it}
		{#if it === 'sep'}
			<hr />
		{:else if it.ready}
			<a href={it.href} class:active={page.url.pathname === it.href || page.url.pathname.startsWith(it.href + '/')}>{it.href === '/batch' && $batch.length > 0 ? `Batch (${$batch.length})` : it.label}</a>
		{:else}
			<span class="disabled" aria-disabled="true" title="coming in a later leg">{it.label}</span>
		{/if}
	{/each}
</nav>
