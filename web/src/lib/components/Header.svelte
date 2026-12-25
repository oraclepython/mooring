<script lang="ts">
	import { goto } from '$app/navigation';
	import DraftBar from './DraftBar.svelte';
	import { effectiveTheme, toggleTheme, type Theme } from '../theme';
	import { onMount } from 'svelte';
	import { logout } from '../stores/session';
	import { resetNotifications, startNotifications, unread } from '../stores/notifications';
	import { startChangeSets } from '../stores/changesets';
	import { instance, loadInstance } from '../stores/instance';

	let logoutFailed = $state(false);
	let theme: Theme = $state(effectiveTheme());

	const host = location.hostname;
	const name = $derived($instance?.fqdn ?? host);
	const why = $derived($instance ? ($instance.fqdn_source === 'ptr' ? 'PTR of ' + $instance.address : 'label: ' + ($instance.reason ?? '')) : undefined);

	onMount(() => {
		void loadInstance();
		const stops = [startNotifications(), startChangeSets()];
		return () => stops.forEach((stop) => stop());
	});

	async function doLogout() {
		logoutFailed = false;
		try {
			await logout();
		} catch {
			logoutFailed = true;
			return;
		}
		resetNotifications();
		await goto('/login');
	}
</script>

<header class="hdr">
	<strong>⚓ Mooring</strong>
	<span class="instance" title={why}>{name}</span>
	<DraftBar />
	<span class="spacer"></span>
	<a class="bell" href="/monitoring/notifications" aria-label={$unread > 0 ? `Notifications, ${$unread} unread` : 'Notifications'}>🔔{#if $unread > 0}<span class="badge">{$unread}</span>{/if}</a>
	<button aria-label="Toggle theme" onclick={() => (theme = toggleTheme())}>{theme === 'dark' ? '☀' : '☾'}</button>
	<button onclick={doLogout}>Log out</button>
	{#if logoutFailed}<span role="alert" class="error">Not logged out: no answer from the API. Try again.</span>{/if}
</header>

<style>
	.bell { text-decoration: none; color: var(--text); }
	.badge { margin-left: 0.2rem; padding: 0 0.4rem; border-radius: 0.8rem; background: var(--error-bg); color: var(--error); font-size: 0.8rem; }
</style>
