<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import { poolCreateBody, poolFormOf, poolFormOfBody, poolPatchBody } from '../pool';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Pool = components['schemas']['Pool'];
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
		initial: Pool | null;
		applyLabel?: string;
		onapply: (body: Record<string, unknown>) => Promise<Problem | null>;
		onqueue: (body: Record<string, unknown>) => BatchOp;
		onreload?: () => void;
		/** the queued step being edited (?step=N): fills the form and swaps Apply/Add for Update step/Cancel */
		step?: Step | null;
		/** called after Add to batch queued the op */
		onadded?: () => void;
		/** Add to batch is off (a new page has no id yet) */
		disabled?: boolean;
		/** the entity exists only in the batch: no Apply (there is nothing to PATCH yet) */
		batchOnly?: boolean;
		children?: Snippet;
	} = $props();

	let f = $state(step ? poolFormOfBody(bodyOf(step), poolFormOf(initial)) : poolFormOf(initial));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? poolPatchBody(initial, f) : poolCreateBody(f));
	let empty = $derived(!!initial && Object.keys(body).length === 0);

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['ranges', 'permits', 'failover_peer'];
	const hit = (e: { path?: string }, p: string) => e.path === p || e.path?.startsWith(p + '[');
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => paths.some((p) => hit(e, p))) ? problem : null);
	const mine = (p: string) => {
		if (!problem || problem.status === 412) return null;
		const errors = (problem.errors ?? []).filter((e) => hit(e, p));
		return errors.length ? { ...problem, errors } : null;
	};
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	<div class="field">
		<span class="lbl">Ranges</span>
		{#each f.ranges as r, i}
			<div class="row">
				<label for={`p-low-${i}`}>Low</label><input id={`p-low-${i}`} class="mono" bind:value={r.low} />
				<label for={`p-high-${i}`}>High</label><input id={`p-high-${i}`} class="mono" bind:value={r.high} />
				<button type="button" aria-label={`Remove range ${i + 1}`} onclick={() => (f.ranges = f.ranges.filter((_, j) => j !== i))}>✕</button>
			</div>
		{/each}
		<div><button type="button" onclick={() => (f.ranges = [...f.ranges, { low: '', high: '' }])}>+ Range</button></div>
		<FieldError problem={mine('ranges')} path="ranges" />
	</div>
	<div class="field">
		<label for="p-permits">Permits</label>
		<textarea id="p-permits" class="mono" rows="3" bind:value={f.permits}></textarea>
		<small class="hint">one allow, deny or ignore line per line, without the final ;</small>
		<FieldError problem={mine('permits')} path="permits" />
	</div>
	<div class="field"><label for="p-peer">Failover peer</label><input id="p-peer" class="mono" bind:value={f.peer} /><FieldError problem={mine('failover_peer')} path="failover_peer" /></div>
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
</form>

<style>
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; }
	.field { display: grid; gap: 0.2rem; }
	.row { display: flex; gap: 0.4rem; align-items: center; }
	.mono { font-family: ui-monospace, monospace; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
</style>
