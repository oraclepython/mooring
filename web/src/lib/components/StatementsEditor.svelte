<script lang="ts">
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import Confirm from './Confirm.svelte';
	import FieldError from './FieldError.svelte';
	import AddToBatch from './AddToBatch.svelte';
	import type { BatchOp } from '../stores/batch';
	import StepActions from './StepActions.svelte';
	import { bodyOf, rowOf, type Step } from '../stepedit';

	type Statement = components['schemas']['Statement'];
	let {
		statements,
		onadd,
		ondelete,
		onreload,
		onqueue,
		step = null
	}: {
		statements: Statement[];
		onadd: (text: string, replace?: string) => Promise<Problem | null>;
		onreload: () => void;
		ondelete: (text: string) => Promise<Problem | null>;
		onqueue?: (kind: 'add' | 'delete', text: string, replace?: string) => BatchOp;
		/** the queued statement step being edited (?step=N): only the add row is shown, holding the queued statement */
		step?: Step | null;
	} = $props();

	let adding = $state(false);
	const row = step ? rowOf(step) : null;
	let text = $state(row?.kind === 'statement' && typeof bodyOf(step!).statement === 'string' ? String(bodyOf(step!).statement) : '');
	const replaced = row?.kind === 'statement' && typeof bodyOf(step!).replace === 'string' ? String(bodyOf(step!).replace) : '';
	let editing = $state<string | null>(null);
	let editText = $state('');
	let confirmDelete = $state<string | null>(null);
	let target = $state<string | null>(null);
	let problem = $state<Problem | null>(null);
	let busy = false;

	async function run(t: string, fn: () => Promise<Problem | null>): Promise<boolean> {
		if (busy) return false;
		busy = true;
		target = t;
		problem = await fn();
		busy = false;
		return problem === null;
	}
	async function applyNew() {
		if (await run('+new', () => onadd(text))) {
			adding = false;
			text = '';
		}
	}
	async function applyEdit(old: string) {
		if (await run(old, () => onadd(editText, old))) editing = null;
	}
	async function del(t: string) {
		confirmDelete = null;
		await run(t, () => ondelete(t));
	}
</script>

{#if step}
	{#if row?.kind === 'statement' && onqueue}
		<section>
			<h2>Statements</h2>
			{#if replaced}<small class="muted">replaces <code class="mono">{replaced}</code></small>{/if}
			<div class="add">
				<input class="mono" aria-label="New statement" bind:value={text} />
				<StepActions {step} op={() => (replaced ? onqueue('add', text, replaced) : onqueue('add', text))} />
			</div>
		</section>
	{/if}
{:else}
<section>
	<h2>Statements</h2>
	<ul class="rows">
		{#each statements as s (s.text)}
			<li>
				{#if editing === s.text}
					<input class="mono" aria-label={`Statement ${s.text}`} bind:value={editText} />
					<button class="primary" onclick={() => applyEdit(s.text)}>Apply to draft</button>
					{#if onqueue}<AddToBatch op={() => onqueue('add', editText, s.text)} />{/if}
					<button onclick={() => (editing = null)}>Cancel</button>
				{:else}
					<code class="mono">{s.text}</code>
					<button aria-label={`Edit statement ${s.text}`} onclick={() => { editing = s.text; editText = s.text; problem = null; }}>✎</button>
					<button aria-label={`Delete statement ${s.text}`} onclick={() => (confirmDelete = s.text)}>✕</button>
					{#if onqueue}<AddToBatch label={`Add delete of statement ${s.text} to batch`} op={() => onqueue('delete', s.text)} />{/if}
				{/if}
				{#if target === s.text}<FieldError {problem} path="statement" {onreload} />{/if}
			</li>
		{/each}
	</ul>
	{#if adding}
		<div class="add">
			<input class="mono" aria-label="New statement" bind:value={text} />
			<button class="primary" onclick={applyNew}>Apply to draft</button>
			{#if onqueue}<AddToBatch op={() => onqueue('add', text)} />{/if}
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
</style>
