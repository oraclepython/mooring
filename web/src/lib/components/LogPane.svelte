<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { onLogLine, type LogLine } from '../stores/drift';

	let lines = $state<LogLine[]>([]);
	let box: HTMLElement | undefined = $state();
	let stick = true;

	onMount(() =>
		onLogLine(async (l) => {
			lines = [...lines, l].slice(-200);
			if (!stick) return;
			await tick();
			if (box) box.scrollTop = box.scrollHeight;
		})
	);
	const scrolled = () => {
		if (box) stick = box.scrollTop + box.clientHeight >= box.scrollHeight - 4;
	};
</script>

<pre class="log-pane" role="log" aria-label="Live log" bind:this={box} onscroll={scrolled}>{#each lines as l (l.seq)}<div>{l.line}</div>{/each}</pre>

<style>
	.log-pane { font-family: ui-monospace, monospace; max-height: 16rem; min-height: 4rem; overflow: auto; margin: 0.5rem 0; padding: 0.4rem; border: 1px solid var(--border); font-size: 0.85em; }
</style>
