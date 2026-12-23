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
		seed = null,
		prefill = null,
		address = undefined,
		onadded,
		disabled = false,
		children
	}: {
		initial: Reservation | null;
		applyLabel?: string;
		onapply: (body: Record<string, unknown>) => Promise<Problem | null>;
		onqueue: (body: Record<string, unknown>) => BatchOp;
		onreload?: () => void;
		/** the queued step being edited (?step=N): fills the form and swaps Apply/Add for Update step/Cancel */
		step?: Step | null;
		/** a queued create's body: the starting values of a reservation that exists only in the batch (no Apply: there is nothing to PATCH yet) */
		seed?: Record<string, unknown> | null;
		/** starting values of a new reservation (a clicked grid cell): unlike seed, Apply stays */
		prefill?: Record<string, unknown> | null;
		/** an address picked outside the form: each new value replaces Fixed addresses, nothing else */
		address?: string;
		/** called after Add to batch queued the op */
		onadded?: () => void;
		/** Add to batch is off (the new-reservation page has no id yet) */
		disabled?: boolean;
		children?: Snippet;
	} = $props();

	const start = step ? bodyOf(step) : (seed ?? prefill);
	let mac = $state(start ? macOfBody(start, macMode(initial)) : macMode(initial)); // which hardware field the form shows; a UI choice only
	let f = $state(start ? formOfBody(start, formOf(initial)) : formOf(initial));
	let picked = address; // the first value came in with prefill
	$effect(() => {
		if (address === undefined || address === picked) return;
		picked = address;
		f.fixed = address;
	});
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? patchBody(initial, f, mac) : createBody(f, mac));
	let empty = $derived(!!initial && Object.keys(body).length === 0);

	// An address in no subnet is a finding, not an error with a path: when that is all, it goes to its field (issue 171).
	function placed(p: Problem | null): Problem | null {
		const fs = p?.findings ?? [];
		if (!p || p.errors?.length || !fs.length || fs.some((x) => x.check !== 'S-host-outside')) return p;
		return { ...p, errors: fs.map((x) => ({ path: 'fixed_addresses', code: x.check, message: `${x.check}: ${x.message}` })) };
	}
	async function apply() {
		if (busy || step) return;
		busy = true;
		problem = placed(await onapply(body));
		busy = false;
	}
	// A 422 whose paths name none of the fields is shown once, at the top.
	const paths = ['name', 'mac', 'hardware', 'client_id', 'ddns_hostname', 'fixed_addresses', 'parent'];
	let loose = $derived(problem && !(problem.errors ?? []).some((e) => paths.some((p) => e.path === p || e.path?.startsWith(p + '.') || e.path?.startsWith(p + '['))) ? problem : null);
	const own = (p: string) => (problem && problem.status !== 412 ? { ...problem, errors: (problem.errors ?? []).filter((e) => e.path === p || e.path?.startsWith(p + '.') || e.path?.startsWith(p + '[')) } : null);
	const mine = (p: string) => { const x = own(p); return x && x.errors.length ? x : null; };
</script>

<form class="grid" onsubmit={(e) => { e.preventDefault(); void apply(); }}>
	<div class="field"><label for="r-name">Name</label><input id="r-name" bind:value={f.name} /><FieldError problem={mine('name')} path="name" /></div>
	<div class="field">
		<label for="r-ddns">DNS hostname</label>
		{#if f.ddnsExpr}
			<code id="r-ddns">{f.ddnsExpr}</code><small class="hint">set by an expression; edit it as a statement</small>
		{:else}
			<input id="r-ddns" class="mono" bind:value={f.ddns} /><small class="hint">{initial ? 'a change of name leaves this as it is; empty sets it to the name' : 'defaults to the name'}</small>
		{/if}
		<FieldError problem={mine('ddns_hostname')} path="ddns_hostname" />
	</div>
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
	<div class="field"><label for="r-cid">Client ID</label><input id="r-cid" class="mono" bind:value={f.clientId} /><small class="hint">a plain name such as myphone (Mooring adds the leading \000), "quoted text" or hex octets such as 00:61:62</small><FieldError problem={mine('client_id')} path="client_id" /></div>
	<div class="field"><label for="r-fixed">Fixed addresses</label><input id="r-fixed" class="mono" bind:value={f.fixed} placeholder="192.0.2.10, 192.0.2.11" /><FieldError problem={mine('fixed_addresses')} path="fixed_addresses" /></div>
	<div class="field">
		<label for="r-parent">Parent</label><input id="r-parent" class="mono" bind:value={f.parent} />
		<small class="hint">global, or the id of a subnet or group (subnet=..., group=...); another value moves the host</small>
		<FieldError problem={mine('parent')} path="parent" />
	</div>
	{#if loose || problem?.status === 412}<FieldError problem={loose ?? problem} path="" onreload={onreload} />{/if}
	<div class="buttons">
		{#if step}
			<StepActions {step} op={() => onqueue(body)} disabled={empty} />
		{:else}
			{#if !seed}<button class="primary" type="submit" disabled={busy || empty}>{applyLabel}</button>{/if}
			<AddToBatch op={() => onqueue(body)} disabled={empty || disabled} {onadded} />
			{@render children?.()}
		{/if}
	</div>
</form>

<style>
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; }
	.field { display: grid; gap: 0.2rem; }
	.mono { font-family: ui-monospace, monospace; }
</style>
