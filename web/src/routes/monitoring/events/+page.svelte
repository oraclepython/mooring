<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { eventTypes, events, eventsDropped, eventsError, appliedFilter, gapNotice, leaveEvents, loadEvents, loadMore, nextCursor } from '../../../lib/stores/events';

	let types = $state<string[]>([]);
	let ip = $state('');
	let mac = $state('');
	const apply = () => void loadEvents({ types: [...types], ip: ip.trim(), mac: mac.trim() });
	onMount(() => {
		apply();
		return leaveEvents;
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
<ProblemList problem={$eventsError} />
{#if $eventsDropped > 0}
	<p class="notice" role="alert">{$eventsDropped} live events could not be read — reload to see them.</p>
{/if}
{#if $gapNotice}
	<p class="notice" role="alert">Some events may be missing from this list after the connection dropped — reload <button onclick={() => void loadEvents(appliedFilter())}>Reload</button></p>
{/if}
<table>
	<thead><tr><th>Time</th><th>Type</th><th>IP</th><th>MAC</th><th>Name</th><th>Line</th></tr></thead>
	<tbody>
		{#each $events as e (e.id)}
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
{#if $nextCursor}<button onclick={() => void loadMore()}>Load more</button>{/if}
