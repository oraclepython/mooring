<script lang="ts" module>
	export type StatementBody = { statement: string } | { name: string; value: string };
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
	import { bodyOf, rowOf, type Step } from '../stepedit';
	import { parameters, type CatalogueParameter, type Scope } from '../stores/catalogue';

	type Statement = components['schemas']['Statement'];
	let {
		scope,
		statements,
		onadd,
		ondelete,
		onreload,
		onqueue,
		step = null,
		section,
		after,
		heading = 'Statements'
	}: {
		scope: Scope;
		statements: Statement[];
		onadd: (body: StatementBody, replace?: string) => Promise<Problem | null>;
		onreload: () => void;
		ondelete: (body: StatementBody) => Promise<Problem | null>;
		onqueue?: (kind: 'add' | 'delete', body: StatementBody, replace?: string) => BatchOp;
		/** the queued statement step being edited (?step=N): only the add row is shown, holding the queued statement */
		step?: Step | null;
		/** offer only the catalogue parameters of this Settings section */
		section?: string;
		/** rendered under each non-editing row */
		after?: Snippet<[Statement]>;
		heading?: string;
	} = $props();

	let catalogue = $state<CatalogueParameter[]>([]);
	onMount(() => {
		parameters(scope).then(
			(c) => (catalogue = c),
			() => {}
		);
	});
	const picker = $derived(section ? catalogue.filter((c) => c.section === section) : catalogue);
	const entryOf = (name: string | undefined) => (name ? catalogue.find((c) => c.name === name.trim()) : undefined);
	/** a statement is edited as a typed value when its parameter is known, not a record, and its value is not an expression */
	const typedEntry = (s: Statement) => {
		const e = entryOf(s.name);
		return e && e.type.kind !== 'record' && typeof s.value === 'string' && !s.value.startsWith('=') ? e : undefined;
	};

	let adding = $state(false);
	const row = step ? rowOf(step) : null;
	const q = step && row?.kind === 'statement' ? bodyOf(step) : {};
	let asText = $state(typeof q.statement === 'string');
	let text = $state(typeof q.statement === 'string' ? q.statement : '');
	let newName = $state(typeof q.name === 'string' ? q.name : '');
	let newValue = $state(typeof q.value === 'string' ? q.value : '');
	const replaced = typeof q.replace === 'string' ? q.replace : '';
	let editing = $state<string | null>(null);
	let editText = $state('');
	let editValue = $state('');
	let confirmDelete = $state<string | null>(null);
	let target = $state<string | null>(null);
	let problem = $state<Problem | null>(null);
	let busy = false;

	const newEntry = $derived(entryOf(newName));
	const newBody = (): StatementBody => (asText ? { statement: text } : { name: newName.trim(), value: newValue });
	const editStatement = $derived(editing ? statements.find((s) => s.text === editing) : undefined);
	const editEntry = $derived(editStatement ? typedEntry(editStatement) : undefined);
	const editBody = (): StatementBody => (editEntry && editStatement ? { name: editStatement.name!, value: editValue } : { statement: editText });
	const paramLabel = (c: CatalogueParameter) => (c.no_effect.includes(scope) ? `${c.name} (no effect here)` : c.name);

	async function run(t: string, fn: () => Promise<Problem | null>): Promise<boolean> {
		if (busy) return false;
		busy = true;
		target = t;
		problem = await fn();
		busy = false;
		return problem === null;
	}
	async function applyNew() {
		if (await run('+new', () => onadd(newBody()))) {
			adding = false;
			text = newName = newValue = '';
			asText = false;
		}
	}
	async function applyEdit(old: string) {
		if (await run(old, () => onadd(editBody(), old))) editing = null;
	}
	async function del(t: string) {
		confirmDelete = null;
		await run(t, () => ondelete({ statement: t }));
	}
	function startEdit(s: Statement) {
		editing = s.text;
		editText = s.text;
		editValue = s.value ?? '';
		problem = null;
	}
	const rowName = (s: Statement) => s.name ?? s.keyword ?? '';
	const rowValue = (s: Statement) => s.value ?? s.text;
</script>

{#snippet newRow(label: string)}
	{#if asText}
		<input class="mono" aria-label={label} bind:value={text} />
		<button type="button" class="link" onclick={() => (asText = false)}>as fields</button>
	{:else}
		<input class="mono" aria-label="New statement parameter" list="statement-params" bind:value={newName} oninput={() => (newValue = '')} />
		<datalist id="statement-params">{#each picker as c}<option value={c.name} label={paramLabel(c)}></option>{/each}</datalist>
		{#if newEntry}
			{#key newName}<TypedField type={newEntry.type} value={newValue} label="New statement value" onchange={(v) => (newValue = v)} />{/key}
		{:else}
			<input class="mono" aria-label="New statement value" bind:value={newValue} />
		{/if}
		{#if newEntry?.no_effect.includes(scope)}<small class="muted">no effect in a {scope}</small>{/if}
		<button type="button" class="link" onclick={() => (asText = true)}>as text</button>
	{/if}
{/snippet}

{#if step}
	{#if row?.kind === 'statement' && onqueue}
		<section>
			<h2>Statements</h2>
			{#if replaced}<small class="muted">replaces <code class="mono">{replaced}</code></small>{/if}
			<div class="add">
				{@render newRow('New statement')}
				<StepActions {step} op={() => (replaced ? onqueue('add', newBody(), replaced) : onqueue('add', newBody()))} />
			</div>
		</section>
	{/if}
{:else}
<section>
	<h2>{heading}</h2>
	<ul class="rows">
		{#each statements as s (s.text)}
			<li>
				{#if editing === s.text}
					<code class="name">{rowName(s)}</code>
					{#if editEntry}
						<TypedField type={editEntry.type} value={editValue} label={`Statement ${s.name}`} onchange={(v) => (editValue = v)} />
					{:else}
						<input class="mono" aria-label={`Statement ${s.text}`} bind:value={editText} />
					{/if}
					<button class="primary" onclick={() => applyEdit(s.text)}>Apply to draft</button>
					{#if onqueue}<AddToBatch op={() => onqueue('add', editBody(), s.text)} />{/if}
					<button onclick={() => (editing = null)}>Cancel</button>
				{:else}
					<code class="name">{rowName(s)}</code>
					<code class="mono">{rowValue(s)}</code>
					<button aria-label={`Edit statement ${s.text}`} onclick={() => startEdit(s)}>✎</button>
					<button aria-label={`Delete statement ${s.text}`} onclick={() => (confirmDelete = s.text)}>✕</button>
					{#if onqueue}<AddToBatch label={`Add delete of statement ${s.text} to batch`} op={() => onqueue('delete', { statement: s.text })} />{/if}
					{#if after}<div class="after">{@render after(s)}</div>{/if}
				{/if}
				{#if target === s.text}<FieldError {problem} path="statement" {onreload} />{/if}
			</li>
		{/each}
	</ul>
	{#if adding}
		<div class="add">
			{@render newRow('New statement')}
			<button class="primary" onclick={applyNew}>Apply to draft</button>
			{#if onqueue}<AddToBatch op={() => onqueue('add', newBody())} />{/if}
			<button onclick={() => (adding = false)}>Cancel</button>
			{#if target === '+new'}<FieldError {problem} path="statement" {onreload} />{/if}
		</div>
	{:else}
		<button onclick={() => { adding = true; problem = null; }}>+ statement</button>
	{/if}
</section>
{/if}
{#if confirmDelete}
	<Confirm message={`Remove this statement from the draft? ${confirmDelete}`} confirmLabel="Delete" onconfirm={() => del(confirmDelete!)} oncancel={() => (confirmDelete = null)} />
{/if}

<style>
	.rows { list-style: none; padding: 0; }
	.rows li { padding: 4px 0; }
	.mono { font-family: ui-monospace, monospace; }
	.after { margin-left: 2px; }
	.name { display: inline-block; min-width: 14em; }
	.link { border: 0; background: none; color: var(--accent, inherit); text-decoration: underline; cursor: pointer; padding: 0 4px; }
</style>
