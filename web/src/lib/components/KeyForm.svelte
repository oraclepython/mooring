<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import { ALGORITHMS, keyCreateBody, keyFormOf, keyFormOfBody, keyPatchBody } from '../keyzone';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';
	import { heldRefs, secretLost } from '../stores/secrets';

	type Key = components['schemas']['Key'];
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
		initial: Key | null;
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

	let f = $state(step ? keyFormOfBody(bodyOf(step), keyFormOf(initial)) : keyFormOf(initial));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? keyPatchBody(initial, f) : keyCreateBody(f));
	let empty = $derived(!!initial && Object.keys(body).length === 0);
	// The step's secret is gone from this tab (reload, session end): it has to be typed again.
	const lost = $derived($heldRefs && !!step && secretLost(step.op));
	// A queued create is not queued twice: after an add the button stays off until the form changes.
	let addedAs = $state('');
	const shape = () => JSON.stringify({ ...body, secret: undefined });
	// An imported long-form algorithm is not in the list: keep it as an extra selected option.
	let algs = $derived<string[]>(f.algorithm && !(ALGORITHMS as string[]).includes(f.algorithm) ? [f.algorithm, ...ALGORITHMS] : ALGORITHMS);

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
		if (!problem) f.secret = '';
	}
	const paths = ['name', 'algorithm', 'secret'];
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
		<label for="k-name">Name</label>
		<input id="k-name" bind:value={f.name} />
		<FieldError problem={mine('name')} path="name" />
	</div>
	<div class="field">
		<label for="k-alg">Algorithm</label>
		<select id="k-alg" bind:value={f.algorithm}>{#each algs as a}<option value={a}>{a}</option>{/each}</select>
		<FieldError problem={mine('algorithm')} path="algorithm" />
	</div>
	<div class="field">
		<label for="k-secret">Secret</label>
		<input id="k-secret" class="mono" type="password" autocomplete="new-password" placeholder={initial ? 'unchanged — type to replace' : 'Base64'} bind:value={f.secret} />
		<small class="hint">Base64. Write-only: the stored secret is never shown.</small>
		<FieldError problem={mine('secret')} path="secret" />
	</div>
	{#if loose || problem?.status === 412}<FieldError problem={loose ?? problem} path="" onreload={onreload} />{/if}
	<div class="buttons">
		{#if step}
			<StepActions {step} op={() => onqueue(body)} disabled={(empty && !lost) || (lost && !f.secret)} />
			{#if lost}<small class="hint">The secret of this step was not kept (page reloaded or session ended); type it again</small>
			{:else if step.op.secretRef}<small class="hint">The secret typed before is kept in this tab; type a new one to replace it</small>{/if}
		{:else}
			{#if !batchOnly}<button class="primary" type="submit" disabled={busy || empty}>{applyLabel}</button>{/if}
			<AddToBatch op={() => onqueue(body)} disabled={empty || disabled || (addedAs === shape() && !f.secret)} onadded={() => { addedAs = shape(); f.secret = ''; onadded?.(); }} />
			{#if f.secret}<small class="hint">In a batch the secret is kept in this tab's memory only; it is lost on reload</small>{/if}
			{@render children?.()}
		{/if}
	</div>
</form>

<style>
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; }
	.field { display: grid; gap: 0.2rem; }
	.mono { font-family: ui-monospace, monospace; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
</style>
