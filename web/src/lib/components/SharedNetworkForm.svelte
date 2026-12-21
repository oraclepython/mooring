<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type SharedNetwork = components['schemas']['SharedNetwork'];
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
		initial: SharedNetwork | null;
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

	// name is writable on create only; PATCH takes parent alone. A new shared network gets its first subnet by moving a subnet into it (that subnet's Parent field), in the same batch.
	const queued = step ? bodyOf(step) : {};
	let name = $state(initial ? '' : String(queued.name ?? ''));
	let parent = $state(typeof queued.parent === 'string' ? queued.parent : (initial?.parent ?? ''));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived.by(() => {
		const b: Record<string, unknown> = {};
		if (!initial) {
			if (name.trim()) b.name = name.trim();
			if (parent.trim()) b.parent = parent.trim();
		} else if (parent.trim() && parent.trim() !== (initial.parent ?? '')) b.parent = parent.trim();
		return b;
	});
	let empty = $derived(!!initial && Object.keys(body).length === 0);

	async function apply() {
		if (busy || step || batchOnly) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['name', 'parent'];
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
		<div class="field"><label for="sn-name">Name</label><input id="sn-name" bind:value={name} /><FieldError problem={mine('name')} path="name" /></div>
		<p class="hint">dhcpd refuses an empty shared network: queue it in a batch together with the subnet that moves into it</p>
	{:else}
		<div class="field"><span class="label">Name</span><span>{initial.name}</span></div>
	{/if}
	<div class="field">
		<label for="sn-parent">Parent</label><input id="sn-parent" class="mono" bind:value={parent} />
		<small class="hint">global, or the id of a subnet, shared network or group; another value moves the shared network</small>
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
	.hint { color: var(--muted); margin: 0; }
	.mono { font-family: ui-monospace, monospace; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
</style>
