<script lang="ts">
	type Field = { name: string; label: string; kind: 'text' | 'select'; options?: { value: string; label: string }[]; placeholder?: string };
	let { fields, applied, onapply }: { fields: Field[]; applied: Record<string, string>; onapply: (values: Record<string, string>) => void } = $props();
	let pending = $state<Record<string, string>>({});
	let seen = '';
	// A new applied set (navigation, chip, reset) replaces whatever was typed.
	$effect(() => {
		const key = JSON.stringify(applied);
		if (key !== seen) {
			seen = key;
			pending = { ...applied };
		}
	});
	const dirty = (n: string) => (pending[n] ?? '') !== (applied[n] ?? '');
	const clean = (v: Record<string, string>) => Object.fromEntries(Object.entries(v).filter(([, x]) => x !== ''));
	const apply = () => onapply(clean(pending));
	const reset = () => {
		pending = {};
		onapply({});
	};
	const remove = (n: string) => {
		const { [n]: _, ...rest } = applied;
		onapply(clean(rest));
	};
	const shown = (f: Field, v: string) => (f.kind === 'select' ? (f.options?.find((o) => o.value === v)?.label ?? v) : v);
	const chips = $derived(fields.filter((f) => (applied[f.name] ?? '') !== ''));
</script>

<form class="tool" onsubmit={(e) => { e.preventDefault(); apply(); }}>
	{#each fields as f (f.name)}
		<label>
			<span class="l">{f.label}</span>
			{#if f.kind === 'select'}
				<select bind:value={pending[f.name]}>
					<option value="">All</option>
					{#each f.options ?? [] as o}<option value={o.value}>{o.label}</option>{/each}
				</select>
			{:else}
				<input type="text" placeholder={f.placeholder} bind:value={pending[f.name]} />
			{/if}
			{#if dirty(f.name)}<span class="na">not applied</span>{/if}
		</label>
	{/each}
	<button type="submit" class="primary">Apply</button>
	<button type="button" onclick={reset}>Reset</button>
</form>
{#if chips.length}
	<div class="chips">
		{#each chips as f (f.name)}
			<span class="fchip">{f.label}: {shown(f, applied[f.name])} <button type="button" aria-label={`Remove filter ${f.label}`} onclick={() => remove(f.name)}>✕</button></span>
		{/each}
	</div>
{/if}

<style>
	.tool { display: flex; gap: 8px; align-items: flex-end; margin-bottom: 8px; flex-wrap: wrap; }
	label { display: flex; flex-direction: column; gap: 2px; font-size: 11px; color: var(--muted); }
	input, select { border: 1px solid var(--border); border-radius: 6px; padding: 4px 8px; font: inherit; font-size: 12px; background: var(--bg); color: var(--text); }
	.na { font-size: 10.5px; border: 1px dashed var(--warn-text); color: var(--warn-text); border-radius: 9px; padding: 0 6px; align-self: flex-start; }
	.chips { display: flex; gap: 6px; flex-wrap: wrap; margin-bottom: 10px; }
	.fchip { display: inline-flex; align-items: center; gap: 4px; font-size: 11px; background: var(--primary-tint); color: var(--primary); border-radius: 10px; padding: 0 4px 0 8px; }
	.fchip button { border: 0; background: none; color: inherit; padding: 0 4px; font-size: 11px; }
</style>
