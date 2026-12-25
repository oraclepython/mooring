<script lang="ts">
	import { api, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import { attemptDone, attemptKey, attemptOpen } from '../../../lib/stores/batchkey';
	import { batch, clear, legacy, remove } from '../../../lib/stores/batch';
	import { get } from 'svelte/store';
	import type { BatchOp } from '../../../lib/stores/batch';
	import { draft, refreshDraft } from '../../../lib/stores/draft';
	import { forSending, secretLost } from '../../../lib/stores/secrets';
	import { onDrift } from '../../../lib/stores/drift';
	import { goto } from '$app/navigation';
	import { onMount } from 'svelte';
	import type { components } from '../../../lib/api/schema';
	import BatchReport from '../../../lib/components/BatchReport.svelte';
	import BatchSteps from '../../../lib/components/BatchSteps.svelte';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import DiffView from '../../../lib/components/DiffView.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';

	type DryRun = components['schemas']['BatchDryRun'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Result = components['schemas']['BatchResult'];
	type Row = { summary?: string; status?: number; error?: string[]; findings?: Finding[] };

	let busy = $state(false);
	let sending = false;
	let confirmClear = $state(false);
	let confirmDeploy = $state(false);
	let attempts = $state(0); // bumped after a request: the kept attempts are in storage, which tells nobody
	// A change set whose answer was lost may be in: the API knows its key, so asking again is safe.
	const again = $derived.by(() => {
		void attempts;
		return $batch.length > 0 && attemptOpen('change-set', $batch);
	});
	// A change set is staged and deployed at once, so a new one must not take changes already in the draft with it.
	const canDeploy = $derived(!busy && $batch.length > 0 && ($draft.changes === 0 || again));
	const question = $derived(
		again ? 'The answer to this change set was lost. Ask again? If it never arrived, it is staged and deployed now, and dhcpd restarts.'
		: $batch.length === 1 ? 'Stage this step and deploy it now? dhcpd restarts.'
		: `Stage these ${$batch.length} steps and deploy them now? dhcpd restarts.`
	);
	let results = $state<Result[]>([]);
	let dry = $state<DryRun | null>(null);
	let staged = $state(false);
	let stagedAnswer = $state<{ warnings?: Finding[]; effects?: Effect[]; repeated?: boolean } | null>(null);
	let problem = $state<Problem | null>(null);
	let stale = $state(false);
	let stepErrors = $state<Record<number, string[]>>({});
	let stepFindings = $state<Record<number, Finding[]>>({});
	let general = $state<Problem | null>(null);
	let allAttributed = $state(false);

	const rows = $derived<Row[]>($batch.map((_, i) => ({ ...(results.find((r) => r.index === i) ?? {}), error: stepErrors[i], findings: stepFindings[i] })));

	// Any queue change (move, remove, add, clear) makes the shown answers stale; the Stage's own clear is not one.
	let seen = JSON.stringify($batch);
	$effect(() => {
		const now = JSON.stringify($batch);
		if (now === seen) return;
		seen = now;
		if (!sending && !staged) reset();
	});

	function reset() {
		results = [];
		dry = null;
		staged = false;
		stagedAnswer = null;
		stale = false;
		stepErrors = {};
		stepFindings = {};
		allAttributed = false;
		general = null;
	}

	const LOST = {
		test: 'The answer was lost; test the batch again',
		stage: 'The answer was lost. Press "Stage batch" again: a batch that is already in is not applied twice.',
		deploy: 'The answer was lost. Press "Stage and deploy" again: a change set that is already in is not started twice.'
	};

	// send runs the queue as one request; the API validates and orders, the page shows its answer.
	async function send(mode: 'test' | 'stage' | 'deploy') {
		if (busy || !$batch.length) return;
		busy = true;
		reset();
		const sent = [...$batch];
		const lost = sent.findIndex(secretLost);
		if (lost >= 0) {
			general = { status: 0, title: `Step ${lost + 1} of the batch holds a key secret that was not kept; edit that step and type it again, or remove it` };
			busy = false;
			return;
		}
		const dryRun = mode === 'test';
		const kind = mode === 'deploy' ? 'change-set' : 'batch';
		sending = true;
		try {
			const etag = await draftEtag();
			if (!etag) {
				general = { status: 0, title: 'The draft ETag could not be read; reload the page' };
				return;
			}
			// A request whose answer was lost is sent again with its key, so it cannot apply twice.
			const header = () => ({ 'If-Match': etag, 'Idempotency-Key': attemptKey(kind, sent) });
			const body = { operations: sent.map(forSending) };
			// A 5xx may come from a gateway and does not say whether the request went in; keep the key then.
			const answeredBy = (response: Response) => {
				if (!dryRun && response.status < 500) attemptDone(kind);
			};
			if (mode === 'deploy') {
				const r = await api.POST('/v1/change-sets', { params: { header: header() }, body });
				answeredBy(r.response);
				const p = problemOf(r.response, r.error);
				if (p) return fail(p);
				dropSent(sent);
				await refreshDraft();
				await goto(`/operations/activity/${encodeURIComponent(r.data!.id)}`);
				return;
			}
			const r = await api.POST('/v1/draft/batch', {
				params: dryRun ? { query: { dry_run: 'true' as const }, header: { 'If-Match': etag } } : { header: header() },
				body
			});
			answeredBy(r.response);
			const p = problemOf(r.response, r.error);
			if (p) return fail(p);
			const data = r.data;
			// The batch went in earlier and the draft has moved on since (a change, a deployment or a discard): keep the steps.
			if (data && 'repeated' in data && data.repeated && data.etag !== etag) {
				general = {
					status: 0,
					title: 'This batch went in earlier, but the draft has changed since. Check the draft and the change history. The steps are kept here: clear them if the change is there, or press "Stage batch" to stage them again.'
				};
				await refreshDraft();
				return;
			}
			results = data?.results ?? [];
			if (data && 'dry_run' in data) {
				dry = data;
				stepFindings = split(data.warnings, sent.length).mine;
			}
			else {
				staged = true;
				stagedAnswer = { warnings: data?.warnings, effects: data?.effects, repeated: !!data && 'repeated' in data && data.repeated === true };
				dropSent(sent);
				await refreshDraft();
			}
		} catch {
			general = { status: 0, title: LOST[mode] };
		} finally {
			attempts++;
			busy = false;
			sending = false;
		}
	}
	// The backend saw the live file change: re-test the queue once (it decides, the page shows).
	onMount(() => onDrift(() => { if (!busy && $batch.length) void send('test'); }));
	// Remove the first N ops that were sent (compared as JSON), keeping any added meanwhile.
	function dropSent(sent: BatchOp[]) {
		const cur = get(batch);
		const same = sent.every((o, i) => JSON.stringify(o) === JSON.stringify(cur[i]));
		if (same) for (let i = 0; i < sent.length; i++) remove(0);
		else clear();
	}
	function fail(p: Problem) {
		if (p.status === 412) {
			stale = true;
			return;
		}
		const rest: NonNullable<Problem['errors']> = [];
		const by: Record<number, string[]> = {};
		for (const e of p.errors ?? []) {
			const m = e.path?.match(/^operations\[(\d+)\]/);
			if (m) (by[+m[1]] ??= []).push(e.message);
			else rest.push(e);
		}
		const { mine, others } = split(p.findings as Finding[] | undefined, $batch.length);
		stepErrors = by;
		stepFindings = mine;
		general = { ...p, errors: rest, findings: others };
		allAttributed = !rest.length && !others.length && (Object.keys(by).length > 0 || Object.keys(mine).length > 0);
		if (allAttributed) general = null;
	}
	// A finding with a step in range belongs to that step's row; the others stay in the lists.
	function split(fs: Finding[] | undefined, n: number) {
		const mine: Record<number, Finding[]> = {};
		const others: Finding[] = [];
		for (const f of fs ?? []) {
			if (typeof f.step === 'number' && f.step >= 0 && f.step < n) (mine[f.step] ??= []).push(f);
			else others.push(f);
		}
		return { mine, others };
	}
</script>

<nav class="crumb"><span>Batch</span></nav>
<h1>Batch</h1>
<p class="muted">{$batch.length} steps, not staged · kept in this browser{$batch.some((o) => o.secretRef) ? ' · key secrets only in this tab\'s memory' : ''}</p>
<div class="bar">
	<button disabled={busy || !$batch.length} onclick={() => send('test')}>Test batch</button>
	<button class="primary" disabled={busy || !$batch.length} onclick={() => send('stage')}>Stage batch</button>
	<button disabled={!canDeploy} onclick={() => (confirmDeploy = true)}>Stage and deploy</button>
	<button class="danger" disabled={!$batch.length} onclick={() => (confirmClear = true)}>Clear</button>
</div>
{#if $draft.changes > 0 && !again}<p class="muted">The draft has changes: deploy or reset it first. <a href="/operations/draft/diff">Draft</a></p>{/if}

{#if stale}
	<div class="problems" role="alert">The draft changed elsewhere — reload. Your queue is kept. <button onclick={() => { reset(); void refreshDraft(); }}>Reload</button></div>
{/if}
<ProblemList problem={general} />
{#if allAttributed}<p class="problems" role="alert">The batch was refused; see the marked steps.</p>{/if}
{#if $legacy.length > 0}
	<section class="legacy" role="status">
		<p>Steps queued by an earlier version of Mooring cannot be used; re-enter them:</p>
		<ol>
			{#each $legacy as o}
				<li><code>{o.method} {o.path}</code>{#if o.body !== undefined}<pre>{JSON.stringify(o.body, null, 2)}</pre>{/if}</li>
			{/each}
		</ol>
		<button onclick={() => legacy.set([])}>Dismiss</button>
	</section>
{/if}
<BatchSteps ops={$batch} {rows} entities={dry?.entities ?? []} />

{#if staged}
	<section role="status">
		<h2>Staged</h2>
		{#if stagedAnswer?.repeated}<p>This batch was already in; it was not applied a second time.</p>{/if}
		<ul>{#each results as r}<li>{r.summary}</li>{/each}</ul>
		<BatchReport warnings={stagedAnswer?.warnings} effects={stagedAnswer?.effects} />
		{#if $draft.changes > 0}<button class="primary" onclick={() => goto('/operations/deploy')}>Review and deploy</button>{/if}
	</section>
{/if}
{#if dry}
	<section class="answer">
		{#if dry.test}
			<h2>dhcpd -t</h2>
			{#if dry.test.ran}
				{#if dry.test.ok}<span class="ok">dhcpd -t passed</span>{:else}
					<span class="error">dhcpd -t found problems</span>
					<ul>{#each dry.test.problems ?? [] as t}<li><code>{t}</code></li>{/each}</ul>
				{/if}
			{:else}
				<span class="muted">dhcpd -t not run: {dry.test.reason}</span>
			{/if}
		{/if}
		<BatchReport warnings={dry.warnings} effects={dry.effects} />
		{#if dry.diff}
			<h3>Diff vs deployed</h3>
			<DiffView text={dry.diff.text} semantic={dry.diff.semantic} />
		{/if}
	</section>
{/if}
{#if confirmDeploy}
	<Confirm message={question} confirmLabel="Stage and deploy" disabled={!canDeploy} onconfirm={() => { confirmDeploy = false; void send('deploy'); }} oncancel={() => (confirmDeploy = false)} />
{/if}
{#if confirmClear}
	<Confirm message="Remove all steps from the batch?" confirmLabel="Clear batch" onconfirm={() => { clear(); reset(); confirmClear = false; }} oncancel={() => (confirmClear = false)} />
{/if}

<style>
	.crumb, .muted { color: var(--muted); }
	.bar { display: flex; gap: 8px; margin: 8px 0; }
	.ok { color: var(--ok-text); background: var(--ok-bg); padding: 1px 6px; border-radius: 3px; }
</style>
