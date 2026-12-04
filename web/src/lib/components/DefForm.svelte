<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import { defCreateBody, defFormOf, defFormOfBody, defPatchBody } from '../optiondefs';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Def = components['schemas']['OptionDefinition'];
	let {
		initial,
		spaces = [],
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
		initial: Def | null;
		spaces?: string[];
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

	let f = $state(step ? defFormOfBody(bodyOf(step), defFormOf(initial)) : defFormOf(initial));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? defPatchBody(initial, f) : defCreateBody(f));
	let empty = $derived(!!initial && Object.keys(body).length === 0);
	let choices = $derived(['dhcp', ...spaces.filter((s) => s !== 'dhcp'), ...(f.space !== 'dhcp' && !spaces.includes(f.space) ? [f.space] : [])]);

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['space', 'name', 'code', 'format'];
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
		<label for="d-space">Space</label>
		<input id="d-space" list="d-spaces" bind:value={f.space} readonly={!!initial} autocomplete="off" />
		<datalist id="d-spaces">{#each choices as s}<option value={s}></option>{/each}</datalist>
		<FieldError problem={mine('space')} path="space" />
	</div>
	<div class="field">
		<label for="d-name">Name</label>
		<input id="d-name" bind:value={f.name} readonly={!!initial} />
		<FieldError problem={mine('name')} path="name" />
	</div>
	<div class="field">
		<label for="d-code">Code</label>
		<input id="d-code" type="number" bind:value={f.code} />
		<FieldError problem={mine('code')} path="code" />
	</div>
	<div class="field">
		<label for="d-format">Format</label>
		<input id="d-format" class="mono" bind:value={f.format} />
		<small class="hint">As dhcpd.conf writes it, e.g. text, unsigned integer 8, array of ip-address.</small>
		<FieldError problem={mine('format')} path="format" />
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
	.mono { font-family: ui-monospace, monospace; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
</style>
