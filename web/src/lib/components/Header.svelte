<script lang="ts">
	import { goto } from '$app/navigation';
	import DraftBar from './DraftBar.svelte';
	import { effectiveTheme, toggleTheme, type Theme } from '../theme';
	import { onMount } from 'svelte';
	import { logout } from '../stores/session';
	import { startNotifications, unread } from '../stores/notifications';

	let theme: Theme = $state(effectiveTheme());
	const instance = location.hostname;

	onMount(() => startNotifications());

	async function doLogout() {
		await logout();
		await goto('/login');
	}
</script>

<header class="hdr">
	<strong>⚓ Mooring</strong>
	<span class="instance">{instance}</span>
	<DraftBar />
	<span class="spacer"></span>
	<a class="bell" href="/notifications" aria-label="Notifications">🔔{#if $unread > 0}<span class="badge">{$unread}</span>{/if}</a>
	<button aria-label="Toggle theme" onclick={() => (theme = toggleTheme())}>{theme === 'dark' ? '☀' : '☾'}</button>
	<button onclick={doLogout}>Log out</button>
</header>

<style>
	.bell { text-decoration: none; color: var(--text); }
	.badge { margin-left: 0.2rem; padding: 0 0.4rem; border-radius: 0.8rem; background: var(--error-bg); color: var(--error); font-size: 0.8rem; }
</style>
