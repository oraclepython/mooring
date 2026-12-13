<script lang="ts">
	let { value, infinite = false, label, onchange }: { value: string; infinite?: boolean; label: string; onchange: (v: string) => void } = $props();

	const UNITS = [
		['days', 86400],
		['hours', 3600],
		['minutes', 60],
		['seconds', 1]
	] as const;
	const secs = (v: string) => (/^\d+$/.test(v) ? Number(v) : 0);
	const initial = (() => {
		const s = secs(value);
		if (s === 0) return { n: value === 'infinite' ? '' : '0', unit: 'seconds' as string };
		const u = UNITS.find(([, m]) => s % m === 0)!;
		return { n: String(s / u[1]), unit: u[0] as string };
	})();
	let n = $state(initial.n);
	let unit = $state(initial.unit);
	let inf = $state(value === 'infinite');
	const mult = () => UNITS.find(([u]) => u === unit)![1];
	function emit() {
		onchange(inf ? 'infinite' : String(Math.round(Number(n || '0') * mult())));
	}
</script>

<span class="dur">
	<input type="number" min="0" step="1" aria-label={label} disabled={inf} bind:value={n} oninput={emit} />
	<select aria-label={label + ' unit'} disabled={inf} bind:value={unit} onchange={emit}>
		{#each UNITS as [u]}<option value={u}>{u}</option>{/each}
	</select>
	{#if infinite}
		<label><input type="checkbox" bind:checked={inf} onchange={emit} /> infinite</label>
	{/if}
</span>
