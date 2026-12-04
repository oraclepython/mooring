<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Subnet = components['schemas']['Subnet'];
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
		initial: Subnet | null;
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

	// network is writable on create only; PATCH takes parent alone.
	const queued = step ? bodyOf(step) : {};
	let network = $state(initial ? '' : String(queued.network ?? ''));
	let parent = $state(typeof queued.parent === 'string' ? queued.parent : (initial?.parent ?? ''));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived.by(() => {
		const b: Record<string, unknown> = {};
		if (!initial) {
			b.network = network.trim();
			if (parent.trim()) b.parent = parent.trim();
		} else if (parent.trim() && parent.trim() !== (initial.parent ?? '')) b.parent = parent.trim();
		return b;
	});
	let empty = $derived(!!initial && Object.keys(body).length === 0);

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['network', 'parent'];
	const hit = (e: { path?: string }, p: string) => e.path === p || e.path?.startsWith(p + '.');
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => paths.some((p) => hit(e, p))) ? problem : null);
	const mine = (p: string) => {
		if (!problem || problem.status === 412) return null;
		const errors = (problem.errors ?? []).filter((e) => hit(e, p));
		return errors.length ? { ...problem, errors } : null;
	};
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	{#if !initial}
		<div class="field"><label for="s-net">Network (CIDR)</label><input id="s-net" class="mono" bind:value={network} placeholder="192.0.2.0/24" /><FieldError problem={mine('network')} path="network" /></div>
	{/if}
	<div class="field">
		<label for="s-parent">Parent</label><input id="s-parent" class="mono" bind:value={parent} />
		<small class="hint">global, or the id of a shared network or group (shared-network=..., group=...); another value moves the subnet</small>
		<FieldError problem={mine('parent')} path="parent" />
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
