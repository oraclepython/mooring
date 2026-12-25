<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import { api, problemOf } from '../../../lib/api/client';
	import NewRows from '../../../lib/components/NewRows.svelte';
	import Pager from '../../../lib/components/Pager.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { pagedList } from '../../../lib/paged.svelte';
	import { onNotification, onOpen } from '../../../lib/stores/drift';
	import { markAllRead, markRead, pageUnread, unread, type Notification } from '../../../lib/stores/notifications';

	const list = pagedList<Notification>({
		names: () => [],
		load: async (q) => {
			const setUnread = pageUnread();
			const { data, response, error } = await api.GET('/v1/notifications', { params: { query: { ...(q.offset && { offset: q.offset }), limit: q.limit } } });
			if (!data) return { rows: [], total: 0, problem: problemOf(response, error) };
			setUnread(data.unread);
			return { rows: data.items, total: data.page.total, problem: null };
		},
		live: { id: (n) => n.id, newer: (a, b) => Date.parse(b.time) - Date.parse(a.time) }
	});

	let actionFailed = $state(false);
	onMount(() => {
		const offNote = onNotification(list.arrived);
		const offOpen = onOpen(list.resync);
		return () => {
			offNote();
			offOpen();
		};
	});

	const read = (n: Notification, at: string) => ({ ...n, read_at: n.read_at ?? at });
	async function one(note: Notification) {
		actionFailed = !(await markRead(note));
		if (!actionFailed) list.update((rows) => rows.map((n) => (n.id === note.id ? read(n, new Date().toISOString()) : n)));
	}
	async function all() {
		actionFailed = !(await markAllRead());
		if (!actionFailed) list.update((rows) => rows.map((n) => read(n, new Date().toISOString())));
	}
	const local = (t: string) => fmtTime(t, $mooring);
	const sev = (s: string) => (s === 'error' ? 'sev-error' : s === 'warn' || s === 'warning' ? 'sev-warn' : 'sev-info');
</script>

<h1>Notifications</h1>
<ProblemList problem={list.problem} />
{#if actionFailed}<p class="error" role="alert">The notification could not be marked read</p>{/if}
<button disabled={$unread === 0} onclick={() => void all()}>Mark all read</button>
<p class="muted">{$unread} unread</p>
<NewRows count={list.fresh} onshow={() => list.page(0)} />
<ul class="notes">
	{#each list.rows as n (n.id)}
		<li class="{sev(n.severity)} {n.read_at ? 'read' : 'unread'}">
			{#if n.type.startsWith('change-set-') && n.entity}<a href={`/operations/activity/${encodeURIComponent(n.entity)}`}><strong>{n.title}</strong></a>{:else if n.type === 'engine-leftovers'}<a href="/operations/activity"><strong>{n.title}</strong></a>{:else}<strong>{n.title}</strong>{/if} <span class="muted">{n.type} · {local(n.time)}</span>
			{#if !n.read_at}<button onclick={() => void one(n)}>Mark read</button>{/if}
		</li>
	{/each}
</ul>
<Pager total={list.total} offset={list.query.offset} limit={list.query.limit} onpage={list.page} onsize={list.size} />

<style>
	.notes { list-style: none; padding: 0; }
	.notes li { padding: 0.4rem 0.6rem; margin-bottom: 0.3rem; border-left: 4px solid var(--border); }
	.read { opacity: 0.7; }
	.sev-error { border-left-color: var(--error); background: var(--error-bg); }
	.sev-warn { border-left-color: var(--orange); background: var(--warn-bg); color: var(--warn-text); }
	.sev-info { border-left-color: var(--primary); }
</style>
