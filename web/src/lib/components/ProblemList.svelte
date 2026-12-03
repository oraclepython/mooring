<script lang="ts">
	import type { Problem } from '../api/client';
	let { problem }: { problem: Problem | null } = $props();
</script>

{#if problem}
	<div class="problems" role="alert">
		<strong>{problem.title ?? `Error ${problem.status}`}</strong>
		{#if problem.errors?.length}
			<ul>
				{#each problem.errors as e}
					<li>{#if e.path}<code>{e.path}</code>: {/if}{e.message}</li>
				{/each}
			</ul>
		{/if}
		{#if problem.findings?.length}
			<ul>
				{#each problem.findings as f}
					<li>{f.check} · <code>{f.subject}</code>: {f.message}</li>
				{/each}
			</ul>
		{/if}
	</div>
{/if}
