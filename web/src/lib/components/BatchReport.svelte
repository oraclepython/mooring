<script lang="ts">
	import type { components } from '../api/schema';
	import Subject from './Subject.svelte';

	let { warnings, effects }: { warnings?: components['schemas']['Finding'][]; effects?: components['schemas']['Effect'][] } = $props();
</script>

{#if (warnings ?? []).length}
	<h3>Warnings ({(warnings ?? []).length})</h3>
	<ul class="warn">{#each warnings ?? [] as w}<li>{typeof w.step === 'number' ? `step ${w.step + 1}: ` : ''}{w.check} · <Subject id={w.id} text={w.subject} />: {w.message}</li>{/each}</ul>
{/if}
{#if (effects ?? []).length}
	<h3>Effects</h3>
	<ul>{#each effects ?? [] as e}<li><Subject id={e.id} text={e.subject} /> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}</ul>
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
</style>
