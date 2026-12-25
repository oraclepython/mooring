<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount, untrack } from 'svelte';
	import { api, problemOf } from '../../../lib/api/client';
	import type { components } from '../../../lib/api/schema';
	import NewRows from '../../../lib/components/NewRows.svelte';
	import Pager from '../../../lib/components/Pager.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { pagedList } from '../../../lib/paged.svelte';
	import { eventTypes, eventsDropped, matches, newest, onEvent, onEventsResync, type DhcpEvent, type EventFilter } from '../../../lib/stores/events';

	const known = (t: string) => (eventTypes as readonly string[]).includes(t);
	const filterOf = (f: Record<string, string>): EventFilter => ({ types: (f.type ?? '').split(',').filter(known), ip: (f.ip ?? '').trim(), mac: (f.mac ?? '').trim() });

	const list = pagedList<DhcpEvent>({
		names: () => ['type', 'ip', 'mac'],
		load: async (q) => {
			const f = filterOf(q.filters);
			const { data, response, error } = await api.GET('/v1/dhcp-events', {
				params: {
					query: {
						...(f.types.length && { type: f.types as components['schemas']['DhcpEventType'][] }),
						...(f.ip && { ip: f.ip }),
						...(f.mac && { mac: f.mac.toLowerCase() }),
						...(q.offset && { offset: q.offset }),
						limit: q.limit
					}
				}
			});
			if (!data) return { rows: [], total: 0, problem: problemOf(response, error) };
			return { rows: data.items, total: data.page.total, problem: null };
		},
		live: { id: (e) => e.id, newer: newest }
	});

	const applied = $derived(filterOf(list.query.filters));
	const appliedKey = $derived(JSON.stringify(applied));
	let types = $state<string[]>([]);
	let ip = $state('');
	let mac = $state('');
	// The inputs follow the address (Apply, Back); a change of page alone leaves what is typed.
	$effect(() => {
		void appliedKey;
		untrack(() => ({ types, ip, mac } = applied));
	});
	const apply = () => list.go({ type: types.join(','), ip: ip.trim(), mac: mac.trim() }, 0, list.query.limit);

	eventsDropped.set(0);
	onMount(() => {
		const offEvent = onEvent((e) => {
			if (matches(applied, e)) list.arrived(e);
		});
		const offResync = onEventsResync(list.resync);
		return () => {
			offEvent();
			offResync();
		};
	});

	const local = (t: string) => (t ? fmtTime(t, $mooring) : '');
	const detailOf = (d: unknown) => (d ?? {}) as { start?: string; end?: string; reason?: string };
</script>

<h1>Events</h1>
<form class="filters" onsubmit={(e) => { e.preventDefault(); apply(); }}>
	<fieldset>
		<legend>Types</legend>
		{#each eventTypes as t}
			<label><input type="checkbox" value={t} bind:group={types} /> {t}</label>
		{/each}
	</fieldset>
	<label>IP <input bind:value={ip} /></label>
	<label>MAC <input bind:value={mac} /></label>
	<button type="submit">Apply</button>
</form>
<ProblemList problem={list.problem} />
{#if $eventsDropped > 0}
	<p class="notice" role="alert">{$eventsDropped} live events could not be read — reload to see them.</p>
{/if}
<NewRows count={list.fresh} onshow={() => list.page(0)} />
<table>
	<thead><tr><th>Time</th><th>Type</th><th>IP</th><th>MAC</th><th>Name</th><th>Line</th></tr></thead>
	<tbody>
		{#each list.rows as e (e.id)}
			<tr>
				<td>{local(e.time)}</td>
				<td>{e.type}</td>
				<td>{e.ip}</td>
				<td>{e.mac}</td>
				<td>{e.name}</td>
				<td>
					{#if e.type === 'gap'}
						{local(detailOf(e.detail).start ?? '')} → {local(detailOf(e.detail).end ?? '')}: {detailOf(e.detail).reason ?? ''}
					{:else}
						{e.line}
					{/if}
				</td>
			</tr>
		{/each}
	</tbody>
</table>
<Pager total={list.total} offset={list.query.offset} limit={list.query.limit} onpage={list.page} onsize={list.size} />
