<script lang="ts">
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import Confirm from './Confirm.svelte';
	import FieldError from './FieldError.svelte';
	import AddToBatch from './AddToBatch.svelte';
	import type { BatchOp } from '../stores/batch';
	import StepActions from './StepActions.svelte';
	import { bodyOf, rowOf, type Step } from '../stepedit';

	type Option = components['schemas']['Option'];
	let {
		options,
		onset,
		ondelete,
		onreload,
		onqueue,
		step = null
	}: {
		options: Option[];
		onset: (name: string, value: string, op?: string) => Promise<Problem | null>;
		onreload: () => void;
		ondelete: (name: string) => Promise<Problem | null>;
		onqueue?: (kind: 'set' | 'delete', name: string, value?: string, op?: string) => BatchOp;
		/** the queued option step being edited (?step=N): only that row is shown, filled from the step */
		step?: Step | null;
	} = $props();

	// The option keywords the API accepts (internal/api/global.go); 'option' is the default and is not sent.
	const OPS = ['option', 'supersede', 'default', 'prepend', 'append'];
	const sendOp = (o: string) => (o && o !== 'option' ? o : undefined);
	const full = (o: Option) => (o.space ? `${o.space}.${o.name}` : o.name);

	let editing = $state<string | null>(null);
	let value = $state('');
	let editOp = $state('option');
	const row = step ? rowOf(step) : null;
	const queued = step ? bodyOf(step) : {};
	let newOp = $state(typeof queued.op === 'string' ? queued.op : 'option');
	let adding = $state(false);
	let newName = $state(row?.kind === 'option' ? row.name : '');
	let newValue = $state(typeof queued.value === 'string' ? queued.value : '');
	let confirmDelete = $state<string | null>(null);
	let target = $state<string | null>(null); // which field the problem belongs to
	let problem = $state<Problem | null>(null);
	let busy = false;

	function edit(o: Option) {
		editing = full(o);
		value = o.value;
		editOp = o.op || 'option';
		problem = null;
	}
	async function run(t: string, fn: () => Promise<Problem | null>): Promise<boolean> {
		if (busy) return false;
		busy = true;
		target = t;
		problem = await fn();
		busy = false;
		return problem === null;
	}
	async function applyEdit(name: string) {
		if (await run(name, () => onset(name, value, sendOp(editOp)))) editing = null;
	}
	let nameless = $derived(!newName.trim());
	async function applyNew() {
		if (nameless) return;
		if (await run('+new', () => onset(newName.trim(), newValue, sendOp(newOp)))) {
			adding = false;
			newName = newValue = '';
			newOp = 'option';
		}
	}
	async function del(name: string) {
		confirmDelete = null;
		await run(name, () => ondelete(name));
	}
</script>

{#if step}
	{#if row?.kind === 'option' && onqueue}
		<section>
			<h2>Options</h2>
			<div class="add">
				<input aria-label="New option name" bind:value={newName} />
				<select aria-label="Op of new option" bind:value={newOp}>{#each OPS as x}<option>{x}</option>{/each}</select>
				<input class="mono" aria-label="New option value" bind:value={newValue} />
				<StepActions {step} disabled={nameless} op={() => onqueue('set', newName.trim(), newValue, sendOp(newOp))} />
			</div>
		</section>
	{/if}
{:else}
<section>
	<h2>Options</h2>
	<ul class="rows">
		{#each options as o (full(o))}
			<li>
				<code class="name">{full(o)}</code>
				{#if editing === full(o)}
					<select aria-label={`Op of ${full(o)}`} bind:value={editOp}>{#each OPS as x}<option>{x}</option>{/each}</select>
					<input class="mono" aria-label={`Value of ${full(o)}`} bind:value />
					<button class="primary" onclick={() => applyEdit(full(o))}>Apply to draft</button>
					{#if onqueue}<AddToBatch op={() => onqueue('set', full(o), value, sendOp(editOp))} />{/if}
					<button onclick={() => (editing = null)}>Cancel</button>
				{:else}
					{#if o.op && o.op !== 'option'}<small class="muted">{o.op}</small>{/if}
					<code class="mono">{o.value}</code>
					<button aria-label={`Edit ${full(o)}`} onclick={() => edit(o)}>✎</button>
					<button aria-label={`Delete ${full(o)}`} onclick={() => (confirmDelete = full(o))}>✕</button>
					{#if onqueue}<AddToBatch label={`Add delete of ${full(o)} to batch`} op={() => onqueue('delete', full(o))} />{/if}
				{/if}
				{#if target === full(o)}<FieldError {problem} path="value" {onreload} />{/if}
			</li>
		{/each}
	</ul>
	{#if adding}
		<div class="add">
			<input aria-label="New option name" bind:value={newName} />
			<select aria-label="Op of new option" bind:value={newOp}>{#each OPS as x}<option>{x}</option>{/each}</select>
			<input class="mono" aria-label="New option value" bind:value={newValue} />
			<button class="primary" disabled={nameless} onclick={applyNew}>Apply to draft</button>
			{#if onqueue}<AddToBatch disabled={nameless} op={() => onqueue('set', newName.trim(), newValue, sendOp(newOp))} />{/if}
			<button onclick={() => (adding = false)}>Cancel</button>
			{#if target === '+new'}<FieldError {problem} path="value" {onreload} />{/if}
		</div>
	{:else}
		<button onclick={() => { adding = true; problem = null; }}>+ option</button>
	{/if}
</section>
{/if}
{#if confirmDelete}
	<Confirm message={`Remove option ${confirmDelete} from the draft?`} confirmLabel="Delete" onconfirm={() => del(confirmDelete!)} oncancel={() => (confirmDelete = null)} />
{/if}

<style>
	.rows { list-style: none; padding: 0; }
	.rows li { padding: 4px 0; }
	.mono { font-family: ui-monospace, monospace; }
	.name { display: inline-block; min-width: 14em; }
</style>
