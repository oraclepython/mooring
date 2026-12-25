<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import { loadAllNotifications, loadMoreNotifications, markAllRead, markRead, notifications, notificationsNext, unread } from '../../../lib/stores/notifications';

	let failed = $state(false);
	let actionFailed = $state(false);
	onMount(() => {
		void loadAllNotifications().then((ok) => (failed = !ok));
	});
	const local = (t: string) => fmtTime(t, $mooring);
	const sev = (s: string) => (s === 'error' ? 'sev-error' : s === 'warn' || s === 'warning' ? 'sev-warn' : 'sev-info');
</script>

<h1>Notifications</h1>
{#if failed}<p class="error" role="alert">The notifications could not be read</p>{/if}
{#if actionFailed}<p class="error" role="alert">The notification could not be marked read</p>{/if}
<button disabled={$unread === 0} onclick={async () => (actionFailed = !(await markAllRead()))}>Mark all read</button>
<p class="muted">{$unread} unread</p>
<ul class="notes">
	{#each $notifications as n (n.id)}
		<li class="{sev(n.severity)} {n.read_at ? 'read' : 'unread'}">
			{#if n.type.startsWith('change-set-') && n.entity}<a href={`/operations/activity/${encodeURIComponent(n.entity)}`}><strong>{n.title}</strong></a>{:else if n.type === 'engine-leftovers'}<a href="/operations/activity"><strong>{n.title}</strong></a>{:else}<strong>{n.title}</strong>{/if} <span class="muted">{n.type} · {local(n.time)}</span>
			{#if !n.read_at}<button onclick={async () => (actionFailed = !(await markRead(n.id)))}>Mark read</button>{/if}
		</li>
	{/each}
</ul>
{#if $notificationsNext}<button onclick={() => void loadMoreNotifications().then((ok) => (failed = !ok))}>Load more</button>{/if}

<style>
	.notes { list-style: none; padding: 0; }
	.notes li { padding: 0.4rem 0.6rem; margin-bottom: 0.3rem; border-left: 4px solid var(--border); }
	.read { opacity: 0.7; }
	.sev-error { border-left-color: var(--error); background: var(--error-bg); }
	.sev-warn { border-left-color: var(--orange); background: var(--warn-bg); color: var(--warn-text); }
	.sev-info { border-left-color: var(--primary); }
</style>
