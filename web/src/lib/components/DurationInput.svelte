<script lang="ts">
	let { value, infinite = false, label, onchange }: { value: string; infinite?: boolean; label: string; onchange: (v: string) => void } = $props();

	const UNITS = [
		['days', 86400],
		['hours', 3600],
		['minutes', 60],
		['seconds', 1]
	] as const;
	const secs = (v: string) => (/^\d+$/.test(v) ? Number(v) : 0);
	const split = (v: string) => {
		if (v === '' || v === 'infinite') return { n: '', unit: 'seconds' as string };
		const s = secs(v);
		if (s === 0) return { n: '0', unit: 'seconds' as string };
		const u = UNITS.find(([, m]) => s % m === 0)!;
		return { n: String(s / u[1]), unit: u[0] as string };
	};
	const initial = split(value);
	let n = $state(initial.n);
	let unit = $state(initial.unit);
	let inf = $state(value === 'infinite');
	// last is the value we know of: our own emit, or the prop; a prop that
	// differs came from outside and replaces what is shown.
	let last = value;
	$effect(() => {
		if (value === last) return;
		last = value;
		const x = split(value);
		n = x.n;
		unit = x.unit;
		inf = value === 'infinite';
	});
	const mult = () => UNITS.find(([u]) => u === unit)![1];
	function emit() {
		if (!inf && n === '') return;
		last = inf ? 'infinite' : String(Math.round(Number(n) * mult()));
		onchange(last);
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
