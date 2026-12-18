<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import { loadAllNotifications, markAllRead, markRead, notifications, unread } from '../../../lib/stores/notifications';

	let failed = $state(false);
	onMount(() => {
		void loadAllNotifications().then((ok) => (failed = !ok));
	});
	const local = (t: string) => fmtTime(t, $mooring);
	const sev = (s: string) => (s === 'error' ? 'sev-error' : s === 'warn' || s === 'warning' ? 'sev-warn' : 'sev-info');
</script>

<h1>Notifications</h1>
{#if failed}<p class="error" role="alert">The notifications could not be read</p>{/if}
<button disabled={$unread === 0} onclick={() => void markAllRead()}>Mark all read</button>
<p class="muted">{$unread} unread</p>
<ul class="notes">
	{#each $notifications as n (n.id)}
		<li class="{sev(n.severity)} {n.read_at ? 'read' : 'unread'}">
			<strong>{n.title}</strong> <span class="muted">{n.type} · {local(n.time)}</span>
			{#if !n.read_at}<button onclick={() => void markRead(n.id)}>Mark read</button>{/if}
		</li>
	{/each}
</ul>

<style>
	.notes { list-style: none; padding: 0; }
	.notes li { padding: 0.4rem 0.6rem; margin-bottom: 0.3rem; border-left: 4px solid var(--border); }
	.read { opacity: 0.7; }
	.sev-error { border-left-color: var(--error); background: var(--error-bg); }
	.sev-warn { border-left-color: var(--orange); background: var(--warn-bg); color: var(--warn-text); }
	.sev-info { border-left-color: var(--primary); }
</style>
