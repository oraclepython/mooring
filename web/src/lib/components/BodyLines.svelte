<script lang="ts">
	import { tick } from 'svelte';
	import type { Problem } from '../api/client';
	import { errorsAt, newKey, type Line } from '../blockform';

	let {
		lines = $bindable(),
		label,
		path,
		problem,
		onstructure
	}: { lines: Line[]; label: string; path: string; problem: Problem | null; onstructure: () => void } = $props();

	let list: HTMLUListElement;
	let plus: HTMLButtonElement;
	// The focus follows: into the new line, or to + line when the focused button went with its line.
	async function add() {
		lines.push({ key: newKey(), text: '' });
		onstructure();
		await tick();
		list.querySelector<HTMLInputElement>('li:last-child input')?.focus();
	}
	function move(i: number, by: number) {
		[lines[i], lines[i + by]] = [lines[i + by], lines[i]];
		onstructure();
	}
	async function remove(i: number) {
		lines.splice(i, 1);
		onstructure();
		await tick();
		plus.focus();
	}
</script>

<ul class="rows" bind:this={list}>
	{#each lines as l, i (l.key)}
		{@const errors = errorsAt(problem, `${path}[${i}]`)}
		<li>
			{#if l.block}
				<span class="muted">nested {l.block.split('=')[0]} block</span> <code>{l.block}</code>
			{:else}
				<input class="mono" aria-label={`${label} line ${i + 1}`} aria-invalid={errors.length ? 'true' : undefined} bind:value={l.text} />
			{/if}
			<button type="button" aria-label={`Move ${label} line ${i + 1} up`} disabled={i === 0} onclick={() => move(i, -1)}>↑</button>
			<button type="button" aria-label={`Move ${label} line ${i + 1} down`} disabled={i === lines.length - 1} onclick={() => move(i, 1)}>↓</button>
			{#if !l.block}<button type="button" class="danger" aria-label={`Remove ${label} line ${i + 1}`} onclick={() => remove(i)}>✕</button>{/if}
			{#each errors as e}<div class="error field-error" role="alert">{e}</div>{/each}
		</li>
	{/each}
</ul>
<button bind:this={plus} type="button" aria-label={`Add line to ${label}`} onclick={add}>+ line</button>

<style>
	.rows { list-style: none; padding: 0; margin: 0; }
	.rows li { padding: 4px 0; }
	.mono { font-family: ui-monospace, monospace; min-width: 28em; }
</style>
