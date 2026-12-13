<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import { idPath } from '../api/paths';
	import type { BatchOp } from '../stores/batch';

	type Subclass = components['schemas']['Subclass'];
	let {
		initial,
		classId = '',
		className = '',
		applyLabel = 'Apply to draft',
		onapply,
		onqueue,
		step = null,
		onadded,
		disabled = false,
		children
	}: {
		initial: Subclass | null;
		classId?: string;
		className?: string;
		applyLabel?: string;
		onapply: (body: Record<string, unknown>) => Promise<Problem | null>;
		onqueue: (body: Record<string, unknown>) => BatchOp;
		step?: Step | null;
		onadded?: () => void;
		disabled?: boolean;
		children?: Snippet;
	} = $props();

	// On edit class and data are read-only: only the delete controls remain.
	const queued = step ? bodyOf(step) : {};
	let data = $state(String(queued.data ?? ''));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived({ class: classId, data: data.trim() });
	let empty = $derived(!data.trim() || !classId);

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['data', 'class'];
	const hit = (e: { path?: string }, p: string) => e.path === p || e.path?.startsWith(p + '.');
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => paths.some((p) => hit(e, p))) ? problem : null);
	const mine = (p: string) => {
		if (!problem || problem.status === 412) return null;
		const errors = (problem.errors ?? []).filter((e) => hit(e, p));
		return errors.length ? { ...problem, errors } : null;
	};
	const label = $derived(initial?.class_name || className || classId);
	const target = $derived(initial?.class ?? classId);
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	<div class="field">
		<span class="label">Class</span>
		<span>{#if target}<a href={`/config/classes/${idPath(target)}/general`}>{label}</a>{/if}</span>
		<FieldError problem={mine('class')} path="class" />
	</div>
	{#if initial}
		<div class="field"><span class="label">Data</span><code>{initial.data}</code></div>
		<div class="buttons">{@render children?.()}</div>
	{:else}
		<div class="field">
			<label for="s-data">Data</label><input id="s-data" class="mono" bind:value={data} />
			<small class="hint">a quoted string or colon-separated hex, e.g. "abc" or 1:2:3</small>
			<FieldError problem={mine('data')} path="data" />
		</div>
		{#if loose}<FieldError problem={loose} path="" />{/if}
		<div class="buttons">
			{#if step}
				<StepActions {step} op={() => onqueue(body)} disabled={empty} />
			{:else}
				<button class="primary" type="submit" disabled={busy || empty}>{applyLabel}</button>
				<AddToBatch op={() => onqueue(body)} disabled={empty || disabled} {onadded} />
			{/if}
		</div>
	{/if}
</form>

<style>
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; }
	.field { display: grid; gap: 0.2rem; }
	.mono { font-family: ui-monospace, monospace; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
</style>
