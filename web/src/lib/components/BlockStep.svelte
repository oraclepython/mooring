<script lang="ts">
	import { onMount } from 'svelte';
	import { problemOf, type Problem } from '../api/client';
	import { entityCall } from '../api/entity';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import { nestedSteps } from '../blockbatch';
	import { KINDS, fromBlock, fromBody, type BlockKind, type BlockModel } from '../blockform';
	import { bodyOf, type Step } from '../stepedit';
	import { batch } from '../stores/batch';
	import BatchOnly from './BatchOnly.svelte';
	import BlockForm from './BlockForm.svelte';
	import ProblemList from './ProblemList.svelte';
	import StepActions from './StepActions.svelte';

	// The queued step of a block (?step=N); `step` comes from localStorage.
	let { step }: { step: Step } = $props();

	const q = bodyOf(step);
	const kind = KINDS.find((k) => k === q.kind);
	const created = step.op.method === 'POST' && kind ? fromBody(kind, q) : null;
	const target = step.op.method === 'PATCH' ? /^\/v1\/blocks\/([a-z0-9-]+=[0-9a-f-]+)$/.exec(step.op.path)?.[1] : undefined;

	// nested creates queued inside this block: their branches must stay where they are
	const own = target ?? (typeof q.id === 'string' ? q.id : '');
	const held = $derived(nestedSteps($batch, own));

	let read = $state.raw<{ was: BlockModel; initial: BlockModel; etag: string } | null>(null);
	let problem = $state<Problem | null>(null);
	async function load() {
		if (!target) return;
		const r = await entityCall('GET', `/v1/blocks/${idPath(target)}`);
		problem = problemOf(r.response, r.error);
		if (r.data) {
			const b = r.data as components['schemas']['Block'];
			const was = fromBlock(b);
			read = { was, initial: fromBody(b.kind as BlockKind, q, was), etag: r.response.headers.get('ETag') ?? '' };
		} else read = null;
	}
	onMount(() => void load());
</script>

{#if created}
	<BlockForm initial={created} {held}>
		{#snippet extra({ body, conflict, lock })}
			<!-- id, branch and branch_text are those of the step: a queued create is changed, not queued anew -->
			<StepActions {step} disabled={conflict} onbusy={lock} op={() => ({ method: 'POST', path: step.op.path, body: { ...body(), ...(q.branch === undefined ? {} : { branch: q.branch }), ...(q.branch_text === undefined ? {} : { branch_text: q.branch_text }), ...(q.id === undefined ? {} : { id: q.id }) }, form: step.form })} />
		{/snippet}
	</BlockForm>
{:else if !target || problem?.status === 404}
	<BatchOnly />
{:else if read}
	{#key read}
		<BlockForm initial={read.initial} was={read.was} {held}>
			{#snippet extra({ body, unchanged, conflict, lock })}
				<StepActions {step} disabled={unchanged || conflict} onbusy={lock} ifMatch={read?.etag || undefined} onreload={load} op={() => ({ method: 'PATCH', path: step.op.path, body: body(), form: step.form })} />
			{/snippet}
		</BlockForm>
	{/key}
{:else if problem}
	<ProblemList {problem} />
{:else}
	<p role="status">Loading…</p>
{/if}
