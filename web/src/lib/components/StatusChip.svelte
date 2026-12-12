<script lang="ts">
	import type { Snippet } from 'svelte';
	let { tone = 'neutral', children }: { tone?: 'ok' | 'warn' | 'error' | 'info' | 'neutral'; children?: Snippet } = $props();
</script>

<span class="chip {tone}">{@render children?.()}</span>

<style>
	.chip { display: inline-block; font-size: 11px; padding: 0 7px; border-radius: 10px; white-space: nowrap; }
	.ok { background: var(--ok-bg); color: var(--ok-text); }
	.warn { background: var(--warn-bg); color: var(--warn-text); }
	.error { background: var(--error-bg); color: var(--error); }
	.info { background: var(--primary-tint); color: var(--primary); }
	.neutral { background: var(--code-bg); color: var(--muted); }
</style>
