<script lang="ts">
	import '../lib/theme.css';
	import { onMount } from 'svelte';
	import { goto, afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import Header from '../lib/components/Header.svelte';
	import AreaBar from '../lib/components/AreaBar.svelte';
	import AreaTabs from '../lib/components/AreaTabs.svelte';
	import { areaOf } from '../lib/areas';
	import LoginOverlay from '../lib/components/LoginOverlay.svelte';
	import { initTheme } from '../lib/theme';
	import { checkSession, installAuthGuard } from '../lib/stores/session';
	import { refreshDraft } from '../lib/stores/draft';
	import { connectDrift } from '../lib/stores/drift';
	import { loadMooring } from '../lib/stores/mooring';

	let { children } = $props();
	let ready = $state(false);
	const onLogin = $derived(page.url.pathname.startsWith('/login'));
	const onOverview = $derived(areaOf(page.url.pathname) === 'overview');

	onMount(() => {
		initTheme();
		installAuthGuard();
	});

	// One event stream for the whole app, opened once the session is known good.
	$effect(() => {
		if (!ready || onLogin) return;
		return connectDrift();
	});

	// Runs on first load and on every navigation (also the one after login).
	afterNavigate(async () => {
		if (onLogin) return;
		if (!ready) {
			if (!(await checkSession())) {
				const here = page.url.pathname + page.url.search;
				await goto('/login?next=' + encodeURIComponent(here));
				return;
			}
			ready = true;
			void loadMooring();
		}
		void refreshDraft();
	});
</script>

{#if onLogin}
	{@render children()}
{:else if ready}
	<div class="shell">
		<Header />
		<div class="body">
			<AreaBar />
			<main class="main">
				{#if !onOverview}<AreaTabs />{/if}
				{@render children()}
			</main>
		</div>
	</div>
	<LoginOverlay />
{/if}
