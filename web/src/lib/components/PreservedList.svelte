<script lang="ts">
	import { mooring } from '../stores/mooring';
	import { refreshDrift } from '../stores/drift';
	import { fmtTime } from '../time';
	import { api, noRead, problemOf, type Problem } from '../api/client';
	import { draftEtag } from '../api/etag';
	import type { components } from '../api/schema';
	import Confirm from './Confirm.svelte';
	import DeployResult from './DeployResult.svelte';
	import Pager from './Pager.svelte';
	import ProblemList from './ProblemList.svelte';

	type Preserved = components['schemas']['Preserved'];
	type Deployment = components['schemas']['Deployment'];
	/** onrestored tells the page that a restore made a new deployment. */
	let { onrestored }: { onrestored?: () => void } = $props();

	const limit = 10;
	let offset = $state(0);
	let rows = $state<Preserved[]>([]);
	let total = $state(0);
	let loaded = $state(false);
	let readProblem = $state<Problem | null>(null);
	let problem = $state<Problem | null>(null); // of Preserve or Delete

	let naming = $state(false);
	let note = $state('');
	let saving = $state(false);
	let saved = $state(false);
	const length = $derived([...note.trim()].length);
	const noteOk = $derived(length >= 1 && length <= 200);

	let restoring = $state<Preserved | null>(null); // the Restore dialog's copy
	let deleting = $state<Preserved | null>(null); // the Delete dialog's copy
	let typed = $state('');
	let busy = $state(false); // a restore or delete runs, or a refused restore waits for Back
	let result = $state<Deployment | null>(null);
	let failure = $state<Problem | null>(null);
	let lost = $state(false);

	// Only the answer to the latest read is shown.
	let seq = 0;
	async function load(at: number) {
		const mine = ++seq;
		try {
			const { data, response, error } = await api.GET('/v1/preserved', { params: { query: { limit, offset: at } } });
			if (mine !== seq) return;
			readProblem = problemOf(response, error);
			if (!data) return;
			const all = data.page?.total ?? 0;
			if (all > 0 && at >= all) {
				offset = Math.floor((all - 1) / limit) * limit;
				return;
			}
			rows = data.preserved ?? [];
			total = all;
			loaded = true;
		} catch {
			if (mine === seq) readProblem = noRead;
		}
	}
	$effect(() => {
		void load(offset);
	});
	const reload = () => load(offset);
	/** toFirst reads the newest page, where a new copy is. */
	function toFirst() {
		if (offset === 0) void reload();
		else offset = 0;
	}

	async function preserve(e: SubmitEvent) {
		e.preventDefault();
		if (saving || !noteOk) return;
		saving = true;
		saved = false;
		problem = null;
		try {
			const { data, response, error } = await api.POST('/v1/preserved', { body: { note: note.trim() } });
			if (data) {
				naming = false;
				note = '';
				saved = true;
				toFirst();
			} else problem = problemOf(response, error);
		} catch {
			problem = { status: 0, title: 'No answer from the API. Check the list before preserving again.' };
			void reload();
		}
		saving = false;
	}

	async function restore() {
		const target = restoring;
		restoring = null;
		if (!target || busy) return;
		busy = true;
		result = null;
		saved = false;
		problem = null;
		const etag = await draftEtag(); // a failed read is a normal problem, not a lost answer
		if (!etag) {
			failure = { status: 0, title: 'The draft ETag could not be read' };
			return;
		}
		try {
			const { data, response, error } = await api.POST('/v1/preserved/{id}/restore', {
				params: { path: { id: target.id }, header: { 'If-Match': etag } }
			});
			if (data && response.status === 201) {
				result = data as Deployment;
				void refreshDrift();
				void reload();
				onrestored?.();
				busy = false;
			} else failure = problemOf(response, error);
		} catch {
			lost = true; // answer lost: the restore may have run; stay locked
		}
	}
	// back clears a failure that was not a lost answer (the next restore reads a fresh ETag).
	function back() {
		failure = null;
		busy = false;
	}

	async function remove() {
		const target = deleting;
		deleting = null;
		if (!target || busy || typed !== target.note) return;
		busy = true;
		saved = false;
		problem = null;
		try {
			const { response, error } = await api.DELETE('/v1/preserved/{id}', { params: { path: { id: target.id } } });
			problem = problemOf(response, error);
		} catch {
			problem = { status: 0, title: 'No answer from the API. The copy may or may not have been deleted.' };
		}
		await reload();
		busy = false;
	}

	const size = (n: number) => (n < 1024 * 1024 ? `${Math.max(1, Math.round(n / 1024))} KB` : `${(n / (1024 * 1024)).toFixed(1)} MB`);

	// [item, Restore button, by hand]
	const what = [
		['dhcpd.conf, with its TSIG keys', 'yes', ''],
		["Mooring's configuration data", 'yes', ''],
		['Backup of the file being replaced', 'yes', ''],
		['dhcpd test and restart', 'yes', ''],
		['dhcpd.leases', 'no', 'only if the current file is lost or damaged; stop dhcpd first'],
		["Mooring's database (history, settings, tokens)", 'no', 'only if the database is lost; stop Mooring first'],
		['.env, .env.leases, TLS key', 'no', 'not in the copy; use your own backup']
	];
</script>

<section class="preserved">
	<h2>Preserved</h2>
	<p class="about">Complete copies that no clean-up removes. Only you can delete them.</p>
	{#if naming}
		<form class="editrow" onsubmit={preserve}>
			<label>Note <input bind:value={note} required placeholder="before the VLAN change" disabled={saving} /></label>
			<button type="submit" class="primary" disabled={saving || !noteOk}>{saving ? 'Preserving…' : 'Preserve'}</button>
			<button type="button" disabled={saving} onclick={() => ((naming = false), (problem = null))}>Cancel</button>
			{#if length > 200}<span class="warn">At most 200 characters.</span>{/if}
		</form>
	{:else}
		<button type="button" onclick={() => ((naming = true), (saved = false))}>Preserve current deployment</button>
	{/if}
	{#if saved}<p role="status">Preserved.</p>{/if}
	<ProblemList {problem} />
	<ProblemList problem={readProblem} />
	<DeployResult deployment={result} problem={failure} {lost} />
	{#if failure && !lost}<button type="button" onclick={back}>Back</button>{/if}

	{#if loaded && rows.length === 0}
		<p class="none">Nothing preserved yet.</p>
	{:else if loaded}
		<table>
			<thead>
				<tr><th>Note</th><th>Created</th><th>Deployment</th><th>Size</th><th>State</th><th><span class="sr">Actions</span></th></tr>
			</thead>
			<tbody>
				{#each rows as p (p.id)}
					<tr>
						<td class="text">{p.note}</td>
						<td>{fmtTime(p.created, $mooring)}</td>
						<td class="text">{#if p.deployment_id}<a href={`/operations/deployments/${p.deployment_id}`}><code>{p.deployment_id}</code></a>{:else}none{/if}</td>
						<td>{size(p.size)}</td>
						<td class="text">
							{#if p.intact}<div>intact</div>{:else}<div class="warn">damaged: {p.damage}</div>{/if}
							{#if p.leases_absent}<div>no leases file</div>{/if}
							{#if p.current}<div>current</div>{/if}
						</td>
						<td>
							<div class="buttons rowactions">
								<button type="button" disabled={p.current || busy} onclick={() => (restoring = p)}>Restore</button>
								<button type="button" class="danger" disabled={busy} onclick={() => ((typed = ''), (deleting = p))}>Delete</button>
							</div>
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
		{#if total > limit}
			<Pager {total} {offset} {limit} sizes={[limit]} onpage={(o) => (offset = o)} onsize={() => {}} />
		{/if}
	{/if}
</section>

{#if restoring}
	<Confirm message={`Restore ${restoring.note}?`} confirmLabel="Restore" onconfirm={restore} oncancel={() => (restoring = null)}>
		<table>
			<thead>
				<tr><th>Item</th><th>Restore button</th><th>By hand</th></tr>
			</thead>
			<tbody>
				{#each what as [item, button, hand]}
					<tr><td>{item}</td><td>{button}</td><td>{hand}</td></tr>
				{/each}
			</tbody>
		</table>
		<p>The steps by hand are in RESTORE.txt, in &lt;data folder&gt;/preserved/{restoring.id}/ on the server.</p>
		{#if !restoring.intact}
			<p class="warn">This copy is damaged ({restoring.damage}). Restore uses Mooring's own data and still works; do not use the damaged file by hand.</p>
		{/if}
		<p>dhcpd restarts.</p>
	</Confirm>
{/if}
{#if deleting}
	<Confirm message={`Delete the preserved copy ${deleting.note}? This cannot be undone.`} confirmLabel="Delete" disabled={typed !== deleting.note} onconfirm={remove} oncancel={() => (deleting = null)}>
		<p><label>Type the note to confirm <input bind:value={typed} autocomplete="off" /></label></p>
	</Confirm>
{/if}

<style>
	.preserved { margin-bottom: 24px; }
	.preserved table { width: 100%; margin-top: 8px; }
	.about, .none { color: var(--muted); }
	.text { overflow-wrap: anywhere; }
	.warn { color: var(--warn-text); background: var(--warn-bg); border-radius: 6px; padding: 0 4px; }
</style>
