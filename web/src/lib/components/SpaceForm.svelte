<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import { spaceCreateBody, spaceFormOf, spaceFormOfBody, spacePatchBody } from '../optiondefs';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Space = components['schemas']['OptionSpace'];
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
		initial: Space | null;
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

	let f = $state(step ? spaceFormOfBody(bodyOf(step), spaceFormOf(initial)) : spaceFormOf(initial));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? spacePatchBody(initial, f) : spaceCreateBody(f));
	let empty = $derived(!!initial && Object.keys(body).length === 0);

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['name', 'code_width', 'length_width', 'hash_size'];
	const hit = (e: { path?: string }, p: string) => e.path === p || e.path?.startsWith(p + '.') || e.path?.startsWith(p + '[');
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => paths.some((p) => hit(e, p))) ? problem : null);
	const mine = (p: string) => {
		if (!problem || problem.status === 412) return null;
		const errors = (problem.errors ?? []).filter((e) => hit(e, p));
		return errors.length ? { ...problem, errors } : null;
	};
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	<div class="field">
		<label for="s-name">Name</label>
		<input id="s-name" bind:value={f.name} readonly={!!initial} />
		<FieldError problem={mine('name')} path="name" />
	</div>
	<div class="field">
		<label for="s-cw">Code width</label>
		<input id="s-cw" type="number" bind:value={f.code_width} />
		<small class="hint">Bytes per option code (1, 2 or 4); empty uses the API default.</small>
		<FieldError problem={mine('code_width')} path="code_width" />
	</div>
	<div class="field">
		<label for="s-lw">Length width</label>
		<input id="s-lw" type="number" bind:value={f.length_width} />
		<small class="hint">Bytes per option length (1 or 2); empty uses the API default.</small>
		<FieldError problem={mine('length_width')} path="length_width" />
	</div>
	<div class="field">
		<label for="s-hs">Hash size</label>
		<input id="s-hs" type="number" bind:value={f.hash_size} />
		<FieldError problem={mine('hash_size')} path="hash_size" />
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
</form>

<style>
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; }
	.field { display: grid; gap: 0.2rem; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
</style>
