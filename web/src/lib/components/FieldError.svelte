<script lang="ts">
	import type { Problem } from '../api/client';
	// Shows the API's answer under the field its `path` names (D1: the message is the API's).
	let { problem, path, onreload }: { problem: Problem | null; path: string; onreload?: () => void } = $props();
	let lines = $derived.by(() => {
		if (!problem) return [];
		if (problem.status === 412) return ['The draft changed elsewhere — reload'];
		const errs = problem.errors ?? [];
		const hit = errs.filter((e) => e.path === path);
		if (hit.length) return hit.map((e) => e.message);
		const out = errs.map((e) => (e.path ? `${e.path}: ${e.message}` : e.message));
		for (const f of problem.findings ?? []) out.push(`${f.check} · ${f.subject}: ${f.message}`);
		if (problem.detail) out.push(problem.detail);
		return out.length ? out : [problem.title ?? `Error ${problem.status}`];
	});
</script>

{#each lines as line}
	<div class="error field-error" role="alert">{line}</div>
{/each}
{#if problem?.status === 412 && onreload}<button onclick={onreload}>Reload</button>{/if}
