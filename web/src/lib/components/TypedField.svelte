<script lang="ts">
	import type { ValueType } from '../stores/catalogue';
	import DurationInput from './DurationInput.svelte';

	let { type, value, label, onchange }: { type: ValueType; value: string; label: string; onchange: (v: string) => void } = $props();
	const range = $derived.by(() => {
		const b = type.bits ?? 32;
		return type.kind === 'uint' ? { min: 0, max: 2 ** b - 1 } : { min: -(2 ** (b - 1)), max: 2 ** (b - 1) - 1 };
	});
	const choices = $derived.by(() => {
		const base = type.kind === 'flag' ? ['true', 'false'] : (type.enum ?? []);
		return value !== '' && !base.includes(value) ? [...base, value] : base;
	});
</script>

{#if type.kind === 'none'}
	<!-- no value -->
{:else if type.kind === 'flag' || type.kind === 'enum'}
	<select aria-label={label} {value} onchange={(e) => onchange(e.currentTarget.value)}>
		{#each choices as c}<option value={c}>{c}</option>{/each}
	</select>
{:else if type.kind === 'uint' || type.kind === 'int'}
	<input type="number" step="1" min={range.min} max={range.max} aria-label={label} {value} oninput={(e) => onchange(e.currentTarget.value)} />
{:else if type.kind === 'duration'}
	<DurationInput {value} infinite={type.infinite ?? false} {label} {onchange} />
{:else}
	<input class="mono" aria-label={label} title={type.kind === 'record' ? type.format : undefined} {value} oninput={(e) => onchange(e.currentTarget.value)} />
{/if}

<style>
	.mono { font-family: ui-monospace, monospace; }
</style>
