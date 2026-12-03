<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import { draftEtag } from '../../lib/api/etag';
	import { batch, clear } from '../../lib/stores/batch';
	import { refreshDraft } from '../../lib/stores/draft';
	import type { components } from '../../lib/api/schema';
	import BatchSteps from '../../lib/components/BatchSteps.svelte';
	import Confirm from '../../lib/components/Confirm.svelte';
	import DiffView from '../../lib/components/DiffView.svelte';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type DryRun = components['schemas']['BatchDryRun'];
	type Result = components['schemas']['BatchResult'];
	type Row = { summary?: string; status?: number; error?: string[] };
	type Line = { check?: string; subject?: string; message?: string; key?: string; old?: string; new?: string };

	let busy = $state(false);
	let confirmClear = $state(false);
	let results = $state<Result[]>([]);
	let dry = $state<DryRun | null>(null);
	let staged = $state(false);
	let problem = $state<Problem | null>(null);
	let stale = $state(false);
	let stepErrors = $state<Record<number, string[]>>({});
	let general = $state<Problem | null>(null);

	const rows = $derived<Row[]>($batch.map((_, i) => ({ ...(results.find((r) => r.index === i) ?? {}), error: stepErrors[i] })));
	const lines = (v: unknown): Line[] => (Array.isArray(v) ? (v as Line[]) : []);

	function reset() {
		results = [];
		dry = null;
		staged = false;
		stale = false;
		stepErrors = {};
		general = null;
	}

	// send runs the queue as one request; the API validates and orders, the page shows its answer.
	async function send(dryRun: boolean) {
		if (busy || !$batch.length) return;
		busy = true;
		reset();
		try {
			const etag = await draftEtag();
			if (!etag) {
				general = { status: 0, title: 'The draft ETag could not be read; reload the page' };
				return;
			}
			const r = await api.POST('/v1/draft/batch', {
				params: { query: dryRun ? { dry_run: 'true' as const } : {}, header: { 'If-Match': etag } },
				body: { operations: $batch.map((o) => ({ method: o.method, path: o.path, body: o.body })) }
			});
			const p = problemOf(r.response, r.error);
			if (p) return fail(p);
			const data = r.data as (DryRun & { results?: Result[] }) | undefined;
			results = data?.results ?? [];
			if (dryRun) dry = data as DryRun;
			else {
				dry = data as DryRun;
				staged = true;
				clear();
				await refreshDraft();
			}
		} catch {
			general = { status: 0, title: 'The answer was lost; reload and check the draft' };
		} finally {
			busy = false;
		}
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
		stepErrors = by;
		general = { ...p, errors: rest };
		if (!rest.length && Object.keys(by).length) general = null;
	}
</script>

<nav class="crumb"><span>Batch</span></nav>
<h1>Batch</h1>
<p class="muted">{$batch.length} steps, not staged · kept in this browser</p>
<div class="bar">
	<button disabled={busy || !$batch.length} onclick={() => send(true)}>Test batch</button>
	<button class="primary" disabled={busy || !$batch.length} onclick={() => send(false)}>Stage batch</button>
	<button disabled={!$batch.length} onclick={() => (confirmClear = true)}>Clear</button>
</div>

{#if stale}
	<div class="problems" role="alert">The draft changed elsewhere — reload. Your queue is kept. <button onclick={() => { reset(); void refreshDraft(); }}>Reload</button></div>
{/if}
<ProblemList problem={general} />
<BatchSteps ops={$batch} {rows} />

{#if staged}
	<section role="status">
		<h2>Staged</h2>
		<ul>{#each results as r}<li>{r.summary}</li>{/each}</ul>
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
		{#if lines(dry.warnings).length}
			<h3>Warnings ({lines(dry.warnings).length})</h3>
			<ul class="warn">{#each lines(dry.warnings) as w}<li>{w.check} · <code>{w.subject}</code>: {w.message}</li>{/each}</ul>
		{/if}
		{#if lines(dry.effects).length}
			<h3>Effects</h3>
			<ul>{#each lines(dry.effects) as e}<li><code>{e.subject}</code> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}</ul>
		{/if}
		{#if dry.diff}
			<h3>Diff vs deployed</h3>
			<DiffView text={dry.diff.text} semantic={dry.diff.semantic} />
		{/if}
	</section>
{/if}
{#if confirmClear}
	<Confirm message="Remove all steps from the batch?" confirmLabel="Clear batch" onconfirm={() => { clear(); reset(); confirmClear = false; }} oncancel={() => (confirmClear = false)} />
{/if}

<style>
	.crumb, .muted { color: var(--muted); }
	.bar { display: flex; gap: 8px; margin: 8px 0; }
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.ok { color: var(--ok-text); background: var(--ok-bg); padding: 1px 6px; border-radius: 3px; }
</style>
