<script module lang="ts">
	import type { Problem } from '../api/client';
	import type { BatchOp } from '../stores/batch';
	import type { Step } from '../stepedit';
	import type { paths } from '../api/schema';
	type IdKind = NonNullable<paths['/v1/ids']['post']['requestBody']>['content']['application/json']['kind'];
	export type NewCtx = {
		create: (body: Record<string, unknown>) => Promise<Problem | null>;
		op: (body: Record<string, unknown>) => BatchOp;
		added: () => void;
		step: Step | null;
		disabled: boolean;
	};
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { answered, api, noRead, problemOf } from '../api/client';
	import { entityCall } from '../api/entity';
	import { draftEtag } from '../api/etag';
	import { idPath } from '../api/paths';
	import ProblemList from './ProblemList.svelte';
	import StepBanner from './StepBanner.svelte';
	import { bodyOf, entityStep, stepState } from '../stepedit';

	let { collection, kind, uiBase, noun, crumb, form }: { collection: string; kind: IdKind; uiBase: string; noun: string; crumb: Snippet; form: Snippet<[NewCtx]> } = $props();

	const st = stepState();
	const own = entityStep(st);

	// The page gets its id when it opens, so Add to batch stays synchronous: a queued create being edited keeps its id, a new page asks the API for one.
	const stepId = own ? bodyOf(own).id : undefined;
	let id = $state<string | null>(typeof stepId === 'string' && stepId ? stepId : null);
	let idProblem = $state<Problem | null>(null);
	$effect(() => {
		if (id) return;
		void (async () => {
			const r = await answered(api.POST('/v1/ids', { body: { kind } }), noRead);
			if (r.data?.id) id = r.data.id;
			else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: `No id could be had for the new ${noun}` };
		})();
	});

	// Create in draft never sends an id: the server assigns one.
	async function create(body: Record<string, unknown>): Promise<Problem | null> {
		const etag = await draftEtag();
		if (!etag) return { status: 0, title: 'The draft ETag could not be read; reload the page' };
		const { data, response, error } = await entityCall('POST', `/v1/${collection}`, { etag, body });
		const made = (data as { id?: string } | undefined)?.id;
		if (!made) return problemOf(response, error);
		await goto(`${uiBase}/${idPath(made)}/general`);
		return null;
	}
	const op = (body: Record<string, unknown>): BatchOp => ({ form: `${uiBase}/new`, method: 'POST', path: `/v1/${collection}`, body: { ...body, id: id ?? '' } });
	// The queued create is an entity of its own: open its page, so more steps can be queued against it.
	const added = () => {
		if (id) void goto(`${uiBase}/${idPath(id)}/general`);
	};
	const ctx: NewCtx = {
		create,
		op,
		added,
		get step() {
			return own;
		},
		get disabled() {
			return !id;
		}
	};
</script>

<nav class="crumb">{@render crumb()} › <span>New</span></nav>
<h1>New {noun}</h1>
<StepBanner {st} />
<ProblemList problem={idProblem} />
{@render form(ctx)}

<style>
	.crumb { color: var(--muted); }
</style>
