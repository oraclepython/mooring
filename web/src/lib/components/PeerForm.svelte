<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Peer = components['schemas']['FailoverPeer'];
	let {
		initial,
		applyLabel = 'Apply to draft',
		onapply,
		onqueue,
		onreload,
		step = null,
		onadded,
		disabled = false,
		batchOnly = false,
		children
	}: {
		initial: Peer | null;
		applyLabel?: string;
		onapply: (body: Record<string, unknown>) => Promise<Problem | null>;
		onqueue: (body: Record<string, unknown>) => BatchOp;
		onreload?: () => void;
		step?: Step | null;
		onadded?: () => void;
		disabled?: boolean;
		batchOnly?: boolean;
		children?: Snippet;
	} = $props();

	// D1: one line per statement; the API parses them.
	const queued = step ? bodyOf(step) : {};
	const linesOf = (l: unknown): string[] => (Array.isArray(l) ? l.map((s) => String((s as { text?: unknown })?.text ?? '')) : []);
	const original = linesOf(initial?.statements);
	let name = $state(typeof queued.name === 'string' ? queued.name : (initial?.name ?? ''));
	let rows = $state<string[]>(queued.statements !== undefined ? linesOf(queued.statements) : [...original]);
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	const shown = $derived(rows.length ? rows : ['']);
	const kept = $derived(rows.map((r) => r.trim()).filter((r) => r !== ''));
	let body = $derived.by(() => {
		const b: Record<string, unknown> = {};
		if (!initial) {
			if (name.trim()) b.name = name.trim();
			if (kept.length) b.statements = kept.map((text) => ({ text }));
			return b;
		}
		if (name.trim() && name.trim() !== initial.name) b.name = name.trim();
		if (JSON.stringify(kept) !== JSON.stringify(original.map((r) => r.trim()).filter((r) => r !== ''))) b.statements = kept.map((text) => ({ text }));
		return b;
	});
	let empty = $derived(!!initial && Object.keys(body).length === 0);

	async function apply() {
		if (busy || step || batchOnly) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const hit = (e: { path?: string }, p: string) => e.path === p || e.path?.startsWith(p + '.') || e.path?.startsWith(p + '[');
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => hit(e, 'name') || hit(e, 'statements')) ? problem : null);
	const mine = (p: string) => {
		if (!problem || problem.status === 412) return null;
		const errors = (problem.errors ?? []).filter((e) => e.path === p);
		return errors.length ? { ...problem, errors } : null;
	};
	// The sent list drops empty rows: an error for statements.N (or statements[N]) is the N-th sent row, shown under the displayed row it came from.
	const sentAt = $derived(shown.flatMap((r, i) => (r.trim() === '' ? [] : [i])));
	const rowProblem = (i: number) => {
		if (!problem || problem.status === 412) return null;
		const k = sentAt.indexOf(i);
		if (k < 0) return null;
		const errors = (problem.errors ?? []).filter((e) => e.path === `statements.${k}` || e.path === `statements[${k}]`);
		return errors.length ? { ...problem, errors } : null;
	};
	const set = (i: number, v: string) => (rows = shown.map((x, j) => (j === i ? v : x)));
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	<div class="field"><label for="p-name">Name</label><input id="p-name" bind:value={name} /><FieldError problem={mine('name')} path="name" /></div>
	<div class="field">
		<span class="label">Statements</span>
		{#each shown as row, i (i)}
			<div class="row">
				<input class="mono" aria-label={`Statement ${i + 1}`} value={row} oninput={(e) => set(i, (e.currentTarget as HTMLInputElement).value)} />
				<button type="button" aria-label={`Remove statement ${i + 1}`} onclick={() => (rows = shown.filter((_, j) => j !== i))}>✕</button>
			</div>
			<FieldError problem={rowProblem(i)} path={`statements.${i}`} />
		{/each}
		<div><button type="button" aria-label="Add statement" onclick={() => (rows = [...shown, ''])}>+ statement</button></div>
		<small class="hint">one peer substatement per line, e.g. primary, address 10.0.0.1, port 647</small>
		<FieldError problem={mine('statements')} path="statements" />
	</div>
	{#if loose || problem?.status === 412}<FieldError problem={loose ?? problem} path="" onreload={onreload} />{/if}
	<div class="buttons">
		{#if step}
			<StepActions {step} op={() => onqueue(body)} disabled={empty} />
		{:else}
			{#if !batchOnly}<button class="primary" type="submit" disabled={busy || empty}>{applyLabel}</button>{/if}
			<AddToBatch op={() => onqueue(body)} disabled={empty || disabled} {onadded} />
			{@render children?.()}
		{/if}
	</div>
	{#if !initial}<p class="hint">A failover peer must be named by a pool: add it to a batch with the pool that uses it</p>{/if}
</form>

<style>
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; }
	.field { display: grid; gap: 0.2rem; }
	.row { display: flex; gap: 4px; }
	.row input { flex: 1; }
	.hint { color: var(--muted); margin: 0; }
	.mono { font-family: ui-monospace, monospace; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
</style>
