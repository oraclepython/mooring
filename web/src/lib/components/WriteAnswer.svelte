<script lang="ts">
	import type { components } from '../api/schema';
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	let { result }: { result: { effects: Effect[]; warnings: Finding[] } | null } = $props();
</script>

{#if result && (result.warnings.length || result.effects.length)}
	<section class="answer" role="status">
		{#if result.warnings.length}
			<ul class="warn">
				{#each result.warnings as w}<li>{w.check} · <code>{w.subject}</code>: {w.message}</li>{/each}
			</ul>
		{/if}
		{#if result.effects.length}
			<ul class="effects">
				{#each result.effects as e}<li><code>{e.subject}</code> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}
			</ul>
		{/if}
	</section>
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
</style>
