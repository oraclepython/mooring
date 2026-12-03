<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import { api } from '../api/client';
	import type { Problem } from '../api/client';
	import { zoneCreateBody, zoneFormOf, zoneFormOfBody, zonePatchBody } from '../keyzone';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Zone = components['schemas']['Zone'];
	let {
		initial,
		applyLabel = 'Apply to draft',
		onapply,
		onqueue,
		onreload,
		step = null,
		children
	}: {
		initial: Zone | null;
		applyLabel?: string;
		onapply: (body: Record<string, unknown>) => Promise<Problem | null>;
		onqueue: (body: Record<string, unknown>) => BatchOp;
		onreload?: () => void;
		/** the queued step being edited (?step=N): fills the form and swaps Apply/Add for Update step/Cancel */
		step?: Step | null;
		children?: Snippet;
	} = $props();

	let f = $state(step ? zoneFormOfBody(bodyOf(step), zoneFormOf(initial)) : zoneFormOf(initial));
	let keyNames = $state<string[]>([]);
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? zonePatchBody(initial, f) : zoneCreateBody(f));
	let empty = $derived(!!initial && Object.keys(body).length === 0);
	// Display only: the names the API lists; a zone's own key stays selectable even if not listed.
	let options = $derived(f.key && !keyNames.includes(f.key) ? [...keyNames, f.key] : keyNames);

	$effect(() => {
		void (async () => {
			const { data } = await api.GET('/v1/keys');
			keyNames = (data?.keys ?? []).map((k) => k.name ?? '').filter(Boolean);
		})();
	});

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	const paths = ['name', 'primary', 'secondary', 'key'];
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
		<label for="z-name">Name</label>
		<input id="z-name" class="mono" bind:value={f.name} readonly={!!initial} />
		<FieldError problem={mine('name')} path="name" />
	</div>
	<div class="field"><label for="z-primary">Primary</label><input id="z-primary" class="mono" bind:value={f.primary} placeholder="192.0.2.53, ns1.example.test." /><FieldError problem={mine('primary')} path="primary" /></div>
	<div class="field"><label for="z-secondary">Secondary</label><input id="z-secondary" class="mono" bind:value={f.secondary} /><FieldError problem={mine('secondary')} path="secondary" /></div>
	<div class="field">
		<label for="z-key">Key</label>
		<input id="z-key" class="mono" list="z-keys" bind:value={f.key} placeholder="(none)" autocomplete="off" />
		<datalist id="z-keys">{#each options as n}<option value={n}></option>{/each}</datalist>
		<FieldError problem={mine('key')} path="key" />
	</div>
	{#if loose || problem?.status === 412}<FieldError problem={loose ?? problem} path="" onreload={onreload} />{/if}
	<div class="buttons">
		{#if step}
			<StepActions {step} op={() => onqueue(body)} disabled={empty} />
		{:else}
			<button class="primary" type="submit" disabled={busy || empty}>{applyLabel}</button>
			<AddToBatch op={() => onqueue(body)} disabled={empty} />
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
