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
	import { checkSession, installAuthGuard, sessionExpired } from '../lib/stores/session';
	import { refreshDraft } from '../lib/stores/draft';
	import { connectDrift, onSessionEnded } from '../lib/stores/drift';
	import { resetNotifications } from '../lib/stores/notifications';
	import { loadMooring } from '../lib/stores/mooring';
	import { forgetSecrets } from '../lib/stores/secrets';

	let { children } = $props();
	let ready = $state(false);
	let unreachable = $state(false);
	const onLogin = $derived(page.url.pathname.startsWith('/login'));
	const onOverview = $derived(areaOf(page.url.pathname) === 'overview');

	onMount(() => {
		initTheme();
		installAuthGuard();
		return onSessionEnded((reason) => {
			forgetSecrets();
			if (reason === 'logout') {
				// logged out here or in another tab: the login page, back here afterwards
				resetNotifications();
				void goto('/login?next=' + encodeURIComponent(page.url.pathname + page.url.search));
			} else sessionExpired.set(true);
		});
	});

	// One event stream for the whole app, opened once the session is known good.
	$effect(() => {
		// closed while the login overlay is up; reopened after its login
		if (!ready || onLogin || $sessionExpired) return;
		return connectDrift();
	});

	async function enter() {
		if (!ready) {
			const s = await checkSession();
			if (s === 'unknown') {
				unreachable = true;
				return;
			}
			if (s === 'no') {
				const here = page.url.pathname + page.url.search;
				await goto('/login?next=' + encodeURIComponent(here));
				return;
			}
			unreachable = false;
			ready = true;
			void loadMooring();
		}
		void refreshDraft();
	}

	// Runs on first load and on every navigation (also the one after login).
	afterNavigate(async () => {
		if (onLogin) {
			sessionExpired.set(false); // the login page replaces the overlay
			return;
		}
		await enter();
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
{:else if unreachable}
	<main class="main">
		<p role="alert">Mooring does not answer. Check the connection, then try again.</p>
		<button onclick={enter}>Try again</button>
	</main>
{/if}
