<script lang="ts">
	import { goto } from '$app/navigation';
	import DraftBar from './DraftBar.svelte';
	import { effectiveTheme, toggleTheme, type Theme } from '../theme';
	import { logout } from '../stores/session';

	let theme: Theme = $state(effectiveTheme());
	const instance = location.hostname;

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
	<button aria-label="Toggle theme" onclick={() => (theme = toggleTheme())}>{theme === 'dark' ? '☀' : '☾'}</button>
	<button onclick={doLogout}>Log out</button>
</header>
