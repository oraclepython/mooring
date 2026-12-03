<script lang="ts">
	let { text = '', semantic = [] }: { text?: string; semantic?: { path: string; kind: string; old: string; new: string }[] } = $props();
	const lines = $derived(text ? text.split('\n') : []);
	function cls(l: string): string {
		if (l.startsWith('+') && !l.startsWith('+++')) return 'add';
		if (l.startsWith('-') && !l.startsWith('---')) return 'remove';
		return '';
	}
</script>

{#if lines.length}
	<pre class="diff">{#each lines as l}<span class="line {cls(l)}">{l}</span>
{/each}</pre>
{:else}
	<p class="muted">No textual difference.</p>
{/if}
{#if semantic.length}
	<h3>Changes</h3>
	<ul class="semantic">
		{#each semantic as e}
			<li><code>{e.path}</code> {e.kind}{#if e.old || e.new}: {e.old} → {e.new}{/if}</li>
		{/each}
	</ul>
{/if}

<style>
	.diff { font-family: ui-monospace, monospace; background: var(--chrome); border: 1px solid var(--border); border-radius: 6px; padding: 8px; overflow: auto; margin: 8px 0; }
	.line { display: block; white-space: pre; }
	.add { background: var(--ok-bg); color: var(--ok-text); }
	.remove { background: var(--error-bg); color: var(--error); }
	.muted { color: var(--muted); }
</style>
