<script lang="ts">
	let { total, offset, limit, sizes = [10, 25, 50, 100, 200], onpage, onsize }: { total: number; offset: number; limit: number; sizes?: number[]; onpage: (offset: number) => void; onsize: (limit: number) => void } = $props();
	const shownSizes = $derived(sizes.includes(limit) ? sizes : [...sizes, limit].sort((a, b) => a - b));
	const from = $derived(total === 0 ? 0 : offset + 1);
	const to = $derived(Math.min(offset + limit, total));
</script>

<div class="pager">
	<span>{from}–{to} of {total}</span>
	<span class="ctl">
		<button type="button" disabled={offset <= 0} onclick={() => onpage(Math.max(0, offset - limit))}>Prev</button>
		<button type="button" disabled={offset + limit >= total} onclick={() => onpage(offset + limit)}>Next</button>
		<label>Per page
			<select value={String(limit)} onchange={(e) => onsize(Number(e.currentTarget.value))}>
				{#each shownSizes as s}<option value={String(s)}>{s}</option>{/each}
			</select>
		</label>
	</span>
</div>

<style>
	.pager { display: flex; justify-content: space-between; align-items: center; padding-top: 8px; color: var(--muted); font-size: 12px; }
	.ctl { display: flex; gap: 8px; align-items: center; }
	select { border: 1px solid var(--border); border-radius: 6px; padding: 3px 6px; font: inherit; background: var(--bg); color: var(--text); }
</style>
