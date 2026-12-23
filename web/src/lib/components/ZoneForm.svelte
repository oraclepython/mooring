<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import { answered, api, noRead } from '../api/client';
	import type { Problem } from '../api/client';
	import { zoneCreateBody, zoneFormOf, zoneFormOfBody, zonePatchBody } from '../keyzone';
	import AddToBatch from './AddToBatch.svelte';
	import StepActions from './StepActions.svelte';
	import { bodyOf, type Step } from '../stepedit';
	import FieldError from './FieldError.svelte';
	import { batch, type BatchOp } from '../stores/batch';

	type Zone = components['schemas']['Zone'];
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
		initial: Zone | null;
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

	let f = $state(step ? zoneFormOfBody(bodyOf(step), zoneFormOf(initial)) : zoneFormOf(initial));
	let keys = $state<{ id: string; name: string }[]>([]);
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let body = $derived(initial ? zonePatchBody(initial, f) : zoneCreateBody(f));
	let empty = $derived(!!initial && Object.keys(body).length === 0);
	// The keys the API lists (value = key id, label = name); a key id the zone holds stays selectable even if not listed (a key created in the batch).
	let keysProblem = $state(false);
	// Keys created by queued steps are offered too: the zone's step then comes after the key's.
	const queuedKeys = $derived($batch.flatMap((o) => {
		const b = o.body as { id?: unknown; name?: unknown } | undefined;
		return o.method === 'POST' && o.path === '/v1/keys' && typeof b?.id === 'string' && typeof b.name === 'string' ? [{ id: b.id, name: b.name }] : [];
	}));
	// The names of the queued keys seen while the form is open: a chosen one keeps its name when its step is removed.
	const seen = new Map<string, string>();
	const offered = $derived(queuedKeys.map((q) => {
		seen.set(q.id, q.name);
		return { id: q.id, name: `${q.name} (in the batch)` };
	}));
	const gone = (id: string) => (seen.has(id) ? `${seen.get(id)} (no longer in the batch)` : id);
	const known = $derived([...keys, ...offered.filter((q) => !keys.some((k) => k.id === q.id))]);
	let options = $derived(f.key && !known.some((k) => k.id === f.key) ? [...known, { id: f.key, name: gone(f.key) }] : known);
	const onlyQueued = $derived(!!f.key && !keys.some((k) => k.id === f.key) && queuedKeys.some((q) => q.id === f.key));

	$effect(() => {
		void (async () => {
			const { data, response } = await answered(api.GET('/v1/keys'), noRead);
			keysProblem = !response.ok;
			keys = (data?.keys ?? []).flatMap((k) => (k.id && k.name ? [{ id: k.id, name: k.name }] : []));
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
		{#if keysProblem}<p role="alert">The keys could not be read</p>{/if}
		<select id="z-key" bind:value={f.key}>
			<option value="">(none)</option>
			{#each options as k (k.id)}<option value={k.id}>{k.name}</option>{/each}
		</select>
		{#if initial && !initial.key && initial.key_name}<small class="hint"><code>{initial.key_name}</code> — not declared</small>{/if}
		<FieldError problem={mine('key')} path="key" />
	</div>
	{#if loose || problem?.status === 412}<FieldError problem={loose ?? problem} path="" onreload={onreload} />{/if}
	<div class="buttons">
		{#if step}
			<StepActions {step} op={() => onqueue(body)} disabled={empty} />
		{:else}
			{#if !batchOnly}<button class="primary" type="submit" disabled={busy || empty || onlyQueued}>{applyLabel}</button>{/if}
			{#if onlyQueued}<small class="hint">This key is only in the batch; add the zone to the batch too</small>{/if}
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
