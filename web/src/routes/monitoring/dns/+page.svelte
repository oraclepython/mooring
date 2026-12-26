<script lang="ts">
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { onMount } from 'svelte';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import Pager from '../../../lib/components/Pager.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import { followed } from '../../../lib/follow.svelte';
	import { pagedList } from '../../../lib/paged.svelte';
	import { onDns } from '../../../lib/stores/drift';
	import { checkNow, actionError, dnsKinds, dnsNotice, dnsStatus, loadStatus, readFindings, removeFinding, statusError, type DnsFinding } from '../../../lib/stores/dns';

	let target = $state<DnsFinding | null>(null);

	const list = pagedList<DnsFinding>({ names: () => ['kind', 'zone', 'open'], load: readFindings });
	const form = followed(() => {
		const f = list.query.filters;
		return { kind: f.kind ?? '', zone: f.zone ?? '', open: f.open !== 'false' };
	});
	function apply() {
		const { kind, open } = form.inputs;
		const zone = form.inputs.zone.trim();
		form.apply({ kind, zone, open });
		list.go({ kind, zone, open: open ? '' : 'false' }, 0, list.query.limit);
	}
	const refresh = () => {
		void loadStatus();
		list.reload();
	};
	onMount(() => {
		void loadStatus();
		return onDns(refresh);
	});

	const local = (t: string | null | undefined) => (t ? fmtTime(t, $mooring) : '');
	const writesOn = $derived($dnsStatus?.writes === 'on');
	const confirmRemove = () => {
		const f = target;
		target = null;
		if (f) void removeFinding(f.id).then((queued) => queued && refresh());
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
		<select bind:value={form.inputs.kind}>
			<option value="">all</option>
			{#each dnsKinds as k}<option value={k}>{k}</option>{/each}
		</select>
	</label>
	<label>Zone <input bind:value={form.inputs.zone} /></label>
	<label><input type="checkbox" bind:checked={form.inputs.open} /> Open only</label>
	<button type="submit">Apply</button>
</form>
<ProblemList problem={list.problem} />
<table>
	<thead><tr><th>Kind</th><th>Zone</th><th>Name</th><th>Type</th><th>Value</th><th>First seen</th><th>Last seen</th><th>Detail</th><th></th></tr></thead>
	<tbody>
		{#each list.rows as f (f.id)}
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
<Pager total={list.total} offset={list.query.offset} limit={list.query.limit} onpage={list.page} onsize={list.size} />
{#if target}
	<Confirm message={`Remove ${target.type} ${target.name} → ${target.value} from DNS?`} onconfirm={confirmRemove} oncancel={() => (target = null)} />
{/if}

<style>
	.ok-line { color: var(--ok-text); }
</style>
