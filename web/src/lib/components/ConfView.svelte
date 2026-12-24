<script lang="ts">
	import { tick } from 'svelte';
	import { marks, runs, type Line, type Row } from '../confdiff';

	// A file or a difference in a window that scrolls inside itself. All of it is text, never HTML.
	let { lines, diff, label }: { lines: Row[]; diff: boolean; label: string } = $props();

	let query = $state('');
	// Both start again when the rows or the query change.
	let cur = $derived.by(() => {
		void lines, query;
		return 0;
	});
	let at = $derived.by(() => {
		void lines;
		return -1;
	});
	let win = $state<HTMLElement>();

	const marked = $derived(marks(lines));
	const gaps = $derived(lines.some((l) => 'skipped' in l));
	const changes = $derived(diff ? runs(lines) : []);
	/** hits lists every place of the query in the rows shown. */
	const hits = $derived.by(() => {
		const out: { row: number; from: number; to: number }[] = [];
		if (!query) return out;
		const q = new RegExp(RegExp.escape(query), 'gi'); // a lower-case copy can be longer than its text
		lines.forEach((l, row) => {
			if (!('text' in l)) return;
			for (const m of l.text.matchAll(q)) out.push({ row, from: m.index, to: m.index + m[0].length });
		});
		return out;
	});
	const byRow = $derived(Map.groupBy(hits.map((h, n) => ({ ...h, n })), (h) => h.row));

	/** parts cuts a line where its mark and its hits start and end. */
	function parts(l: Line, row: number) {
		const mark = marked.get(l);
		const found = byRow.get(row) ?? [];
		const cuts = [...new Set([0, l.text.length, ...(mark ?? []), ...found.flatMap((h) => [h.from, h.to])])].sort((a, b) => a - b);
		return cuts.slice(1).map((to, i) => {
			const from = cuts[i];
			const hit = found.find((h) => h.from <= from && to <= h.to);
			return { text: l.text.slice(from, to), changed: !!mark && mark[0] <= from && to <= mark[1], hit: !!hit, current: hit?.n === cur };
		});
	}

	/** reveal brings what selector names into the part of the window that is on the screen; the page moves only for the rest. */
	async function reveal(selector: string) {
		await tick();
		const el = win?.querySelector(selector);
		if (!win || !el) return;
		const e = el.getBoundingClientRect();
		const w = win.getBoundingClientRect();
		const top = Math.max(w.top, 0);
		const bottom = Math.min(w.bottom, innerHeight);
		if (e.top < top || e.bottom > bottom) win.scrollTop += e.top - top - Math.max(bottom - top, 0) / 3;
		if (e.left < w.left || e.right > w.right) win.scrollLeft += e.left - w.left - w.width / 3;
		el.scrollIntoView?.({ block: 'nearest' }); // the last lines cannot come higher
	}
	function step(by: number) {
		if (!hits.length) return;
		cur = (cur + by + hits.length) % hits.length;
		void reveal('.current');
	}
	function change(by: number) {
		at = at < 0 && by < 0 ? changes.length - 1 : (at + by + changes.length) % changes.length;
		void reveal(`[data-row="${changes[at][0]}"]`);
	}
	function input(value: string) {
		query = value;
		void reveal('.current');
	}
	function key(e: KeyboardEvent) {
		if (e.key === 'Enter') step(e.shiftKey ? -1 : 1);
		else if (e.key === 'Escape') query = '';
		else return;
		e.preventDefault();
	}
	const inRun = (i: number) => at >= 0 && !!changes[at] && i >= changes[at][0] && i < changes[at][1];
</script>

<div class="bar">
	<input type="search" aria-label="Find in file" placeholder="Find in file" value={query} oninput={(e) => input(e.currentTarget.value)} onkeydown={key} />
	<span class="muted" aria-live="polite">{!query ? '' : hits.length ? `${cur + 1} of ${hits.length}` : gaps ? 'No match in the lines shown.' : 'No match.'}</span>
	<button disabled={!hits.length} onclick={() => step(1)}>Next</button>
	<button disabled={!hits.length} onclick={() => step(-1)}>Previous</button>
	{#if changes.length}
		<span class="muted changes" aria-live="polite">{at + 1} of {changes.length} changes</span>
		<button onclick={() => change(1)}>Next change</button>
		<button onclick={() => change(-1)}>Previous change</button>
	{/if}
</div>
<!-- svelte-ignore a11y_no_noninteractive_tabindex (a window that scrolls must be reachable by keyboard) -->
<div class="win" role="region" aria-label={label} tabindex="0" bind:this={win}>
	<div class="rows">
		{#each lines as l, i}
			{#if 'skipped' in l}
				<div class="row gap">⋯ {l.skipped} unchanged lines</div>
			{:else}
				<div class="row" class:add={l.op === '+'} class:remove={l.op === '-'} class:at={inRun(i)} data-row={i}>
					{#if diff}<span class="num old">{l.old ?? ''}</span>{/if}<span class="num new">{l.new ?? ''}</span>{#if diff}<span class="sign">{l.op}</span>{/if}<span class="text">{#each parts(l, i) as p}{#if p.changed || p.hit}<mark class:changed={p.changed} class:hit={p.hit} class:current={p.current}>{p.text}</mark>{:else}{p.text}{/if}{/each}</span>
				</div>
			{/if}
		{/each}
	</div>
</div>

<style>
	.bar { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; margin: 8px 0; }
	.changes { margin-left: auto; }
	.muted { color: var(--muted); }
	.win { max-height: 65vh; overflow: auto; max-width: 100%; background: var(--chrome); border: 1px solid var(--border); border-radius: 6px; font-family: ui-monospace, monospace; }
	.rows { width: max-content; min-width: 100%; padding: 4px 0; }
	.row { display: flex; white-space: pre; }
	.num, .sign { flex: none; user-select: none; color: var(--muted); }
	.num { width: 6ch; padding-right: 1ch; text-align: right; }
	.sign { width: 2ch; text-align: center; }
	.text { padding: 0 8px 0 4px; }
	.gap { color: var(--muted); padding: 2px 8px; user-select: none; }
	.add { background: var(--ok-bg); }
	.add .text, .add .sign { color: var(--ok-text); }
	.remove { background: var(--error-bg); }
	.remove .text, .remove .sign { color: var(--error); }
	.at { box-shadow: inset 3px 0 0 var(--primary); }
	mark { color: inherit; background: transparent; }
	.add mark.changed { background: color-mix(in srgb, var(--ok-text) 30%, var(--ok-bg)); color: var(--text); }
	.remove mark.changed { background: color-mix(in srgb, var(--error) 30%, var(--error-bg)); color: var(--text); }
	.row mark.hit { background: var(--warn-bg); color: var(--text); }
	.row mark.current { background: color-mix(in srgb, var(--warn-text) 40%, var(--warn-bg)); outline: 2px solid var(--primary); }
</style>
