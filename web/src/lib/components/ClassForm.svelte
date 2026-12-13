<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Class = components['schemas']['Class'];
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
		initial: Class | null;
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

	// name is writable always (a rename); keyword on create only.
	const queued = step ? bodyOf(step) : {};
	let name = $state(initial ? (initial.name ?? '') : String(queued.name ?? ''));
	let keyword = $state(initial?.keyword ?? (typeof queued.keyword === 'string' ? queued.keyword : 'class'));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived.by(() => {
		const b: Record<string, unknown> = {};
		if (!initial) {
			if (name.trim()) b.name = name.trim();
			b.keyword = keyword;
		} else if (name.trim() && name.trim() !== (initial.name ?? '')) b.name = name.trim();
		return b;
	});
	let empty = $derived(initial ? Object.keys(body).length === 0 : !name.trim());

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['name', 'keyword'];
	const hit = (e: { path?: string }, p: string) => e.path === p || e.path?.startsWith(p + '.');
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => paths.some((p) => hit(e, p))) ? problem : null);
	const mine = (p: string) => {
		if (!problem || problem.status === 412) return null;
		const errors = (problem.errors ?? []).filter((e) => hit(e, p));
		return errors.length ? { ...problem, errors } : null;
	};
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	<div class="field">
		<label for="c-name">Name</label><input id="c-name" bind:value={name} />
		{#if initial}<small class="hint">Renaming updates the class's subclasses</small>{/if}
		<FieldError problem={mine('name')} path="name" />
	</div>
	{#if !initial}
		<div class="field">
			<label for="c-keyword">Keyword</label>
			<select id="c-keyword" bind:value={keyword}>
				<option value="class">class</option>
				<option value="vendor-class">vendor-class</option>
				<option value="user-class">user-class</option>
			</select>
			<FieldError problem={mine('keyword')} path="keyword" />
		</div>
	{:else}
		<div class="field"><span class="label">Keyword</span><span>{initial.keyword}</span></div>
	{/if}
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
