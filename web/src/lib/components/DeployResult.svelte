<script lang="ts">
	import type { Problem } from '../api/client';
	import QuestionLink from './QuestionLink.svelte';
	import type { components } from '../api/schema';

	type Deployment = components['schemas']['Deployment'];
	type DeployProblem = Problem & { step?: string; deployment_status?: string; problems?: string[]; deployment?: Deployment; semantic_diff?: { [k: string]: string }[] };
	let { deployment = null, problem = null, lost = false }: { deployment?: Deployment | null; problem?: DeployProblem | null; lost?: boolean } = $props();
</script>

{#if lost}
	<div class="problems" role="alert">
		<strong>No answer from the API.</strong> The deployment may or may not have run — open <a href="/operations/deployments">Deployments</a> and check before deploying again.
	</div>
{:else if problem}
	<div class="problems" role="alert">
		{#if problem.step}<strong>{problem.title ?? 'Deployment failed'}</strong><div>Failed at step {problem.step}</div>{:else}<strong>{problem.title ?? `Error ${problem.status}`}</strong>{/if}
		{#if problem.deployment_status}<div>Deployment status: {problem.deployment_status}</div>{/if}
		{#if problem.errors?.length}
			<ul>{#each problem.errors as e}<li>{e.message}</li>{/each}</ul>
		{/if}
		{#if problem.semantic_diff?.length}
			<p>Differences between the live file and the last deployment (secrets masked):</p>
			<ul class="diff">{#each problem.semantic_diff as d}<li>{Object.entries(d).map(([k, v]) => `${k}: ${v}`).join(' · ')}</li>{/each}</ul>
			<p><a href="/operations/drift">Drift</a></p>
		{/if}
		{#if problem.problems?.length}
			<pre>{problem.problems.join('\n')}</pre>
		{/if}
		{#if problem.deployment}<div>Deployment <code>{problem.deployment.id}</code>{#if problem.deployment.backup}, backup <code>{problem.deployment.backup}</code>{/if}</div>{/if}
		<QuestionLink id={problem.operation} />
	</div>
{:else if deployment}
	<div class="ok" role="status">
		<strong>{deployment.record_only ? 'Recorded (no file change)' : 'Applied'}</strong>
		<div>Deployment <code>{deployment.id}</code> · status {deployment.status}</div>
		{#if deployment.backup}<div>Backup <code>{deployment.backup}</code></div>{/if}
	</div>
{/if}

<style>
	.ok { background: var(--ok-bg); color: var(--ok-text); padding: 8px 12px; border-radius: 6px; margin: 8px 0; }
	.diff { font-family: ui-monospace, monospace; }
	pre { margin: 4px 0 0; font-family: ui-monospace, monospace; white-space: pre-wrap; }
</style>
