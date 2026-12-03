<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import { createBody, formOf, formOfBody, macMode, macOfBody, patchBody } from '../reservation';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import type { BatchOp } from '../stores/batch';

	type Reservation = components['schemas']['Reservation'];
	let {
		initial,
		applyLabel = 'Apply to draft',
		onapply,
		onqueue,
		onreload,
		step = null,
		children
	}: {
		initial: Reservation | null;
		applyLabel?: string;
		onapply: (body: Record<string, unknown>) => Promise<Problem | null>;
		onqueue: (body: Record<string, unknown>) => BatchOp;
		onreload?: () => void;
		/** the queued step being edited (?step=N): fills the form and swaps Apply/Add for Update step/Cancel */
		step?: Step | null;
		children?: Snippet;
	} = $props();

	let mac = $state(step ? macOfBody(bodyOf(step), macMode(initial)) : macMode(initial)); // which hardware field the form shows; a UI choice only
	let f = $state(step ? formOfBody(bodyOf(step), formOf(initial)) : formOf(initial));
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? patchBody(initial, f, mac) : createBody(f, mac));
	let empty = $derived(!!initial && Object.keys(body).length === 0);

	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = await onapply(body);
		busy = false;
	}
	// A 422 whose paths name none of the fields is shown once, at the top.
	const paths = ['name', 'mac', 'hardware', 'client_id', 'fixed_addresses', 'parent'];
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => paths.some((p) => e.path === p || e.path?.startsWith(p + '.') || e.path?.startsWith(p + '['))) ? problem : null);
	const own = (p: string) => (problem && problem.status !== 412 ? { ...problem, errors: (problem.errors ?? []).filter((e) => e.path === p || e.path?.startsWith(p + '.') || e.path?.startsWith(p + '[')) } : null);
	const mine = (p: string) => { const x = own(p); return x && x.errors.length ? x : null; };
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	<div class="field"><label for="r-name">Name</label><input id="r-name" bind:value={f.name} /><FieldError problem={mine('name')} path="name" /></div>
	<div class="field" role="radiogroup" aria-label="Hardware kind">
		<label><input type="radio" name="r-kind" checked={mac} onchange={() => (mac = true)} /> MAC</label>
		<label><input type="radio" name="r-kind" checked={!mac} onchange={() => (mac = false)} /> Other hardware</label>
	</div>
	{#if mac}
		<div class="field"><label for="r-mac">MAC address</label><input id="r-mac" class="mono" bind:value={f.mac} /><FieldError problem={mine('mac')} path="mac" /></div>
	{:else}
		<div class="field">
			<label for="r-hwt">Hardware type</label>
			<select id="r-hwt" bind:value={f.hwType}>{#each ['ethernet', 'token-ring', 'fddi', 'infiniband'] as t}<option>{t}</option>{/each}</select>
			<label for="r-hwa">Hardware address</label><input id="r-hwa" class="mono" bind:value={f.hwAddress} />
			<FieldError problem={mine('hardware')} path="hardware" />
		</div>
	{/if}
	<div class="field"><label for="r-cid">Client ID</label><input id="r-cid" class="mono" bind:value={f.clientId} placeholder={'"\\000hostname"'} /><small class="hint">"quoted text" (escapes such as \000 allowed) or hex octets such as 00:61:62</small><FieldError problem={mine('client_id')} path="client_id" /></div>
	<div class="field"><label for="r-fixed">Fixed addresses</label><input id="r-fixed" class="mono" bind:value={f.fixed} placeholder="192.0.2.10, 192.0.2.11" /><FieldError problem={mine('fixed_addresses')} path="fixed_addresses" /></div>
	<div class="field">
		<label for="r-parent">Parent</label><input id="r-parent" class="mono" bind:value={f.parent} />
		<small class="hint">global, subnet:NETWORK_PREFIX (e.g. subnet:10.5.0.0_24), group:ID-OR-NAME or shared-network:NAME; another value moves the host</small>
		<FieldError problem={mine('parent')} path="parent" />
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
