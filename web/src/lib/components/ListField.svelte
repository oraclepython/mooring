<script lang="ts">
	import type { ValueType } from '../stores/catalogue';
	import TypedField from './TypedField.svelte';

	let { of, items, label, onchange }: { of: ValueType; items: string[]; label: string; onchange: (items: string[]) => void } = $props();
	const shown = $derived(items.length ? items : ['']);
</script>

<span class="list">
	{#each shown as it, i (i)}
		<span class="item">
			<TypedField type={of} value={it} label={`${label} ${i + 1}`} onchange={(v) => onchange(shown.map((x, j) => (j === i ? v : x)))} />
			<button type="button" class="danger" aria-label={`Remove item ${i + 1} of ${label}`} onclick={() => onchange(shown.filter((_, j) => j !== i))}>✕</button>
		</span>
	{/each}
	<button type="button" aria-label={`Add item to ${label}`} onclick={() => onchange([...shown, ''])}>+ item</button>
</span>

<style>
	.list { display: inline-flex; flex-wrap: wrap; gap: 4px; align-items: center; }
</style>
