<script lang="ts">
	import QuestionLink from './QuestionLink.svelte';
	import Subject from './Subject.svelte';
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
					<li>{f.check} · <Subject id={f.id} text={f.subject} />: {f.message}</li>
				{/each}
			</ul>
		{/if}
		<QuestionLink id={problem.operation} />
	</div>
{/if}
