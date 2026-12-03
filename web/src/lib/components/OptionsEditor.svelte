<script lang="ts">
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import Confirm from './Confirm.svelte';
	import FieldError from './FieldError.svelte';
	import AddToBatch from './AddToBatch.svelte';
	import type { BatchOp } from '../stores/batch';

	type Option = components['schemas']['Option'];
	let {
		options,
		onset,
		ondelete,
		onreload,
		onqueue
	}: {
		options: Option[];
		onset: (name: string, value: string) => Promise<Problem | null>;
		onreload: () => void;
		ondelete: (name: string) => Promise<Problem | null>;
		onqueue?: (kind: 'set' | 'delete', name: string, value?: string) => BatchOp;
	} = $props();

	const full = (o: Option) => (o.space ? `${o.space}.${o.name}` : o.name);

	let editing = $state<string | null>(null);
	let value = $state('');
	let adding = $state(false);
	let newName = $state('');
	let newValue = $state('');
	let confirmDelete = $state<string | null>(null);
	let target = $state<string | null>(null); // which field the problem belongs to
	let problem = $state<Problem | null>(null);
	let busy = false;

	function edit(o: Option) {
		editing = full(o);
		value = o.value;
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
		if (await run(name, () => onset(name, value))) editing = null;
	}
	async function applyNew() {
		if (await run('+new', () => onset(newName, newValue))) {
			adding = false;
			newName = newValue = '';
		}
	}
	async function del(name: string) {
		confirmDelete = null;
		await run(name, () => ondelete(name));
	}
</script>

<section>
	<h2>Options</h2>
	<ul class="rows">
		{#each options as o (full(o))}
			<li>
				<code class="name">{full(o)}</code>
				{#if editing === full(o)}
					<input class="mono" aria-label={`Value of ${full(o)}`} bind:value />
					<button class="primary" onclick={() => applyEdit(full(o))}>Apply to draft</button>
					{#if onqueue}<AddToBatch op={() => onqueue('set', full(o), value)} />{/if}
					<button onclick={() => (editing = null)}>Cancel</button>
				{:else}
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
			<input class="mono" aria-label="New option value" bind:value={newValue} />
			<button class="primary" onclick={applyNew}>Apply to draft</button>
			{#if onqueue}<AddToBatch op={() => onqueue('set', newName, newValue)} />{/if}
			<button onclick={() => (adding = false)}>Cancel</button>
			{#if target === '+new'}<FieldError {problem} path="value" {onreload} />{/if}
		</div>
	{:else}
		<button onclick={() => { adding = true; problem = null; }}>+ option</button>
	{/if}
</section>
{#if confirmDelete}
	<Confirm message={`Remove option ${confirmDelete} from the draft?`} confirmLabel="Delete" onconfirm={() => del(confirmDelete!)} oncancel={() => (confirmDelete = null)} />
{/if}

<style>
	.rows { list-style: none; padding: 0; }
	.rows li { padding: 4px 0; }
	.mono { font-family: ui-monospace, monospace; }
	.name { display: inline-block; min-width: 14em; }
</style>
