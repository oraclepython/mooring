<script lang="ts" module>
	export type OptionBody = { value?: string; items?: string[]; op?: string };
</script>

<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import Confirm from './Confirm.svelte';
	import FieldError from './FieldError.svelte';
	import AddToBatch from './AddToBatch.svelte';
	import type { BatchOp } from '../stores/batch';
	import StepActions from './StepActions.svelte';
	import TypedField from './TypedField.svelte';
	import ListField from './ListField.svelte';
	import { bodyOf, rowOf, type Step } from '../stepedit';
	import { options as loadOptions, optionFull, type CatalogueOption, type Scope } from '../stores/catalogue';

	type Option = components['schemas']['Option'];
	let {
		scope,
		options,
		onset,
		ondelete,
		onreload,
		onqueue,
		step = null,
		section,
		after,
		heading = 'Options'
	}: {
		scope: Scope;
		options: Option[];
		onset: (name: string, body: OptionBody) => Promise<Problem | null>;
		onreload: () => void;
		ondelete: (name: string) => Promise<Problem | null>;
		onqueue?: (kind: 'set' | 'delete', name: string, body?: OptionBody) => BatchOp;
		/** the queued option step being edited (?step=N): only that row is shown, filled from the step */
		step?: Step | null;
		/** offer only the catalogue options of this Settings section */
		section?: string;
		/** rendered under each non-editing row */
		after?: Snippet<[Option]>;
		heading?: string;
	} = $props();

	// The option keywords the API accepts (internal/api/global.go); 'option' is the default and is not sent.
	const OPS = ['option', 'supersede', 'default', 'prepend', 'append'];
	const sendOp = (o: string) => (o && o !== 'option' ? o : undefined);
	const full = (o: Option) => (o.space ? `${o.space}.${o.name}` : o.name);

	let catalogue = $state<CatalogueOption[]>([]);
	let unavailable = $state(false);
	onMount(() => {
		loadOptions(scope).then(
			(c) => (catalogue = c),
			() => (unavailable = true)
		);
	});
	const picker = $derived(section ? catalogue.filter((c) => c.section === section) : catalogue);
	const entryOf = (name: string): CatalogueOption | undefined => {
		const n = name.trim();
		return n ? catalogue.find((c) => optionFull(c) === n || `${c.space}.${c.name}` === n || `${c.space}.${c.name}` === 'dhcp.' + n) : undefined;
	};
	/** list: a list type; typed: a known non-list type; text: anything else (unknown name or an expression) */
	const modeOf = (e: CatalogueOption | undefined, hasItems: boolean, expression = false): 'list' | 'typed' | 'text' =>
		expression || !e ? 'text' : e.type.kind === 'list' ? (hasItems ? 'list' : 'text') : 'typed';
	const bodyOfValue = (mode: string, v: string, items: string[], op: string): OptionBody => ({
		...(mode === 'list' ? { items } : { value: v }),
		...(sendOp(op) ? { op: sendOp(op) } : {})
	});
	const noEffect = (e: CatalogueOption | undefined) => !!e && e.no_effect.includes(scope);

	let editing = $state<string | null>(null);
	let value = $state('');
	let items = $state<string[]>([]);
	let editOp = $state('option');
	const row = step ? rowOf(step) : null;
	const queued = step ? bodyOf(step) : {};
	let newOp = $state(typeof queued.op === 'string' ? queued.op : 'option');
	let adding = $state(false);
	let newName = $state(row?.kind === 'option' ? row.name : '');
	let newValue = $state(typeof queued.value === 'string' ? queued.value : '');
	let newItems = $state<string[]>(Array.isArray(queued.items) ? (queued.items as string[]) : []);
	let confirmDelete = $state<string | null>(null);
	let target = $state<string | null>(null); // which field the problem belongs to
	let problem = $state<Problem | null>(null);
	let busy = false;

	const newEntry = $derived(entryOf(newName));
	const newMode = $derived(modeOf(newEntry, true));
	let editHasItems = $state(false);
	let editExpression = $state(false);
	const editEntry = $derived(editing ? entryOf(editing) : undefined);
	const editMode = $derived(modeOf(editEntry, editHasItems, editExpression));
	const newBody = () => bodyOfValue(newMode, newValue, newItems, newOp);

	function edit(o: Option) {
		editing = full(o);
		value = o.value;
		items = o.items ? [...o.items] : [];
		editHasItems = !!o.items;
		editExpression = !!o.expression;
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
	const editBody = () => bodyOfValue(editMode, value, items, editOp);
	async function applyEdit(name: string) {
		if (await run(name, () => onset(name, editBody()))) editing = null;
	}
	let nameless = $derived(!newName.trim());
	async function applyNew() {
		if (nameless) return;
		if (await run('+new', () => onset(newName.trim(), newBody()))) {
			adding = false;
			newName = newValue = '';
			newItems = [];
			newOp = 'option';
		}
	}
	async function del(name: string) {
		confirmDelete = null;
		await run(name, () => ondelete(name));
	}
</script>

{#snippet newRow()}
	<input aria-label="New option name" list="option-names" bind:value={newName} />
	<datalist id="option-names">{#each picker as c}<option value={optionFull(c)}></option>{/each}</datalist>
	<select aria-label="Op of new option" bind:value={newOp}>{#each OPS as x}<option>{x}</option>{/each}</select>
	{#if newMode === 'list' && newEntry && newEntry.type.of}
		<ListField of={newEntry.type.of} items={newItems} label="New option value" onchange={(v) => (newItems = v)} />
	{:else if newMode === 'typed' && newEntry}
		<TypedField type={newEntry.type} value={newValue} label="New option value" onchange={(v) => (newValue = v)} />
	{:else}
		<input class="mono" aria-label="New option value" bind:value={newValue} />
	{/if}
	{#if noEffect(newEntry)}<small class="muted">no effect in a {scope}</small>{/if}
{/snippet}

{#if step}
	{#if row?.kind === 'option' && onqueue}
		<section>
			<h2>Options</h2>
			<div class="add">
				{@render newRow()}
				<StepActions {step} disabled={nameless} op={() => onqueue('set', newName.trim(), newBody())} />
			</div>
		</section>
	{/if}
{:else}
<section>
	<h2>{heading}</h2>
	{#if unavailable}<small class="muted">option list unavailable</small>{/if}
	<ul class="rows">
		{#each options as o (full(o))}
			<li>
				<code class="name">{full(o)}</code>
				{#if editing === full(o)}
					<select aria-label={`Op of ${full(o)}`} bind:value={editOp}>{#each OPS as x}<option>{x}</option>{/each}</select>
					{#if editMode === 'list' && editEntry?.type.of}
						<ListField of={editEntry.type.of} {items} label={`Value of ${full(o)}`} onchange={(v) => (items = v)} />
					{:else if editMode === 'typed' && editEntry}
						<TypedField type={editEntry.type} {value} label={`Value of ${full(o)}`} onchange={(v) => (value = v)} />
					{:else}
						<input class="mono" aria-label={`Value of ${full(o)}`} bind:value />
					{/if}
					{#if noEffect(editEntry)}<small class="muted">no effect in a {scope}</small>{/if}
					<button class="primary" onclick={() => applyEdit(full(o))}>Apply to draft</button>
					{#if onqueue}<AddToBatch op={() => onqueue('set', full(o), editBody())} />{/if}
					<button onclick={() => (editing = null)}>Cancel</button>
				{:else}
					{#if o.op && o.op !== 'option'}<small class="muted">{o.op}</small>{/if}
					<code class="mono">{o.value}</code>
					<button aria-label={`Edit ${full(o)}`} onclick={() => edit(o)}>✎</button>
					<button aria-label={`Delete ${full(o)}`} onclick={() => (confirmDelete = full(o))}>✕</button>
					{#if onqueue}<AddToBatch label={`Add delete of ${full(o)} to batch`} op={() => onqueue('delete', full(o))} />{/if}
					{#if after}<div class="after">{@render after(o)}</div>{/if}
				{/if}
				{#if target === full(o)}<FieldError {problem} path="value" {onreload} />{/if}
			</li>
		{/each}
	</ul>
	{#if adding}
		<div class="add">
			{@render newRow()}
			<button class="primary" disabled={nameless} onclick={applyNew}>Apply to draft</button>
			{#if onqueue}<AddToBatch disabled={nameless} op={() => onqueue('set', newName.trim(), newBody())} />{/if}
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
	.after { margin-left: 2px; }
	.name { display: inline-block; min-width: 14em; }
</style>
