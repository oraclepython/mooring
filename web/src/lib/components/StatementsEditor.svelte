<script lang="ts">
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import Confirm from './Confirm.svelte';
	import FieldError from './FieldError.svelte';

	type Statement = components['schemas']['Statement'];
	let {
		statements,
		onadd,
		ondelete,
		onreload
	}: {
		statements: Statement[];
		onadd: (text: string) => Promise<Problem | null>;
		onreload: () => void;
		ondelete: (text: string) => Promise<Problem | null>;
	} = $props();

	let adding = $state(false);
	let text = $state('');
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
	async function del(t: string) {
		confirmDelete = null;
		await run(t, () => ondelete(t));
	}
</script>

<section>
	<h2>Statements</h2>
	<ul class="rows">
		{#each statements as s (s.text)}
			<li>
				<code class="mono">{s.text}</code>
				<button aria-label={`Delete statement ${s.text}`} onclick={() => (confirmDelete = s.text)}>✕</button>
				{#if target === s.text}<FieldError {problem} path="statement" {onreload} />{/if}
			</li>
		{/each}
	</ul>
	{#if adding}
		<div class="add">
			<input class="mono" aria-label="New statement" bind:value={text} />
			<button class="primary" onclick={applyNew}>Apply to draft</button>
			<button onclick={() => (adding = false)}>Cancel</button>
			{#if target === '+new'}<FieldError {problem} path="statement" {onreload} />{/if}
		</div>
	{:else}
		<button onclick={() => { adding = true; problem = null; }}>+ statement</button>
	{/if}
</section>
{#if confirmDelete}
	<Confirm message={`Remove this statement from the draft? ${confirmDelete}`} confirmLabel="Delete" onconfirm={() => del(confirmDelete!)} oncancel={() => (confirmDelete = null)} />
{/if}

<style>
	.rows { list-style: none; padding: 0; }
	.rows li { padding: 4px 0; }
	.mono { font-family: ui-monospace, monospace; }
</style>
