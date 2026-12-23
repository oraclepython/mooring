<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { onDns } from '../../../lib/stores/drift';
	import { checkNow, actionError, currentFilter, dnsKinds, dnsNotice, dnsStatus, findings, findingsError, loadFindings, loadMore, nextCursor, refreshDns, removeFinding, statusError, type DnsFinding, type DnsKind } from '../../../lib/stores/dns';

	const start = currentFilter();
	let kind = $state<DnsKind | ''>(start.kind);
	let zone = $state(start.zone);
	let open = $state(start.open);
	let target = $state<DnsFinding | null>(null);

	const apply = () => void loadFindings({ kind, zone: zone.trim(), open });
	onMount(() => {
		void refreshDns();
		return onDns(() => void refreshDns());
	});

	const local = (t: string | null | undefined) => (t ? fmtTime(t, $mooring) : '');
	const writesOn = $derived($dnsStatus?.writes === 'on');
	const confirmRemove = () => {
		const f = target;
		target = null;
		if (f) void removeFinding(f.id);
	};
</script>

<h1>DNS</h1>
{#if $dnsStatus}
	<section class="status">
		<p>Writes: {$dnsStatus.writes}</p>
		{#if $dnsStatus.writes === 'off'}
			<p class="notice">Report only: Mooring writes nothing to DNS until MOORING_DNS_WRITES=on.</p>
		{/if}
		<p>Gate: {$dnsStatus.gate.open ? 'open' : 'closed'}{#if $dnsStatus.gate.reason} ({$dnsStatus.gate.reason}){/if}</p>
		<table>
			<thead><tr><th>Zone</th><th>Server</th><th>Mode</th><th>Updates</th><th>Last check</th><th>Last error</th></tr></thead>
			<tbody>
				{#each $dnsStatus.zones as z (z.name)}
					<tr><td>{z.name}</td><td>{z.server}</td><td>{z.mode}</td><td>{z.updates}</td><td>{local(z.last_check)}</td><td>{z.last_error}</td></tr>
				{/each}
			</tbody>
		</table>
		<p>Queue: {$dnsStatus.queue.pending} pending, {$dnsStatus.queue.failing} failing{#if $dnsStatus.queue.next_due}, next due {local($dnsStatus.queue.next_due)}{/if}</p>
		<p>Last sweep: {local($dnsStatus.last_sweep) || 'never'}</p>
	</section>
{/if}
<button onclick={() => void checkNow()}>Check now</button>
{#if $dnsNotice}<p class="ok-line" role="status">{$dnsNotice}</p>{/if}
<ProblemList problem={$statusError} />
<ProblemList problem={$actionError} />

<h2>Findings</h2>
<form class="filters" onsubmit={(e) => { e.preventDefault(); apply(); }}>
	<label>Kind
		<select bind:value={kind}>
			<option value="">all</option>
			{#each dnsKinds as k}<option value={k}>{k}</option>{/each}
		</select>
	</label>
	<label>Zone <input bind:value={zone} /></label>
	<label><input type="checkbox" bind:checked={open} /> Open only</label>
	<button type="submit">Apply</button>
</form>
<ProblemList problem={$findingsError} />
<table>
	<thead><tr><th>Kind</th><th>Zone</th><th>Name</th><th>Type</th><th>Value</th><th>First seen</th><th>Last seen</th><th>Detail</th><th></th></tr></thead>
	<tbody>
		{#each $findings as f (f.id)}
			<tr>
				<td>{f.kind}</td><td>{f.zone}</td><td>{f.name}</td><td>{f.type}</td><td>{f.value}</td>
				<td>{local(f.first_seen)}</td><td>{local(f.last_seen)}</td><td>{f.detail}</td>
				<td>
					{#if f.removable}
						<button class="danger" disabled={!writesOn} title={writesOn ? undefined : 'Writes are off'} onclick={() => (target = f)}>Remove</button>
					{/if}
				</td>
			</tr>
		{/each}
	</tbody>
</table>
{#if $nextCursor}<button onclick={() => void loadMore()}>Load more</button>{/if}
{#if target}
	<Confirm message={`Remove ${target.type} ${target.name} → ${target.value} from DNS?`} onconfirm={confirmRemove} oncancel={() => (target = null)} />
{/if}

<style>
	.ok-line { color: var(--ok-text); }
</style>
