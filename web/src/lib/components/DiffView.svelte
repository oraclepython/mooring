<script lang="ts">
	let { text = '', effects = [] }: { text?: string; effects?: { subject?: string; key?: string; old?: string; new?: string; conditional?: boolean; kind?: string }[] } = $props();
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
{#if effects.length}
	<h3>Effects</h3>
	<ul class="effects">
		{#each effects as e}
			<li><code>{e.subject}</code> {e.key}: {e.old ?? ''} → {e.new ?? ''}{#if e.conditional} (conditional){/if}</li>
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
