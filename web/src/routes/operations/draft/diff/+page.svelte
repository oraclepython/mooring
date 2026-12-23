<script lang="ts">
	import { api, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import { refreshDrift } from '../../../../lib/stores/drift';
	import { draft } from '../../../../lib/stores/draft';
	import DiffView from '../../../../lib/components/DiffView.svelte';
	import Confirm from '../../../../lib/components/Confirm.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';

	let text = $state('');
	let semantic = $state<NonNullable<Awaited<ReturnType<typeof load>>>['semantic']>([]);
	let problem = $state<Problem | null>(null);
	let confirming = $state(false);
	let count = $state(0);

	async function load() {
		const { data, response, error } = await api.GET('/v1/draft/diff');
		if (data) return data;
		problem = problemOf(response, error);
		return null;
	}
	$effect(() => {
		void load().then((d) => {
			text = d?.text ?? '';
			semantic = d?.semantic ?? [];
		});
		void api.GET('/v1/draft').then(({ data }) => (count = data?.changes.length ?? 0));
	});

	async function discard() {
		confirming = false;
		const etag = await draftEtag();
		if (!etag) {
			problem = { status: 0, title: 'The draft ETag could not be read' };
			return;
		}
		try {
			const { response, error } = await api.DELETE('/v1/draft', { params: { header: { 'If-Match': etag } } });
			problem = problemOf(response, error);
		} catch {
			problem = { status: 0, title: 'No answer from the API; the discard may not have happened' };
			return;
		}
		if (!problem) {
			text = '';
			semantic = [];
			count = 0;
			void refreshDrift();
		}
	}
</script>

<h1>Draft diff</h1>
<ProblemList {problem} />
<DiffView {text} {semantic} />
<button class="danger" disabled={count === 0 && $draft.changes === 0} onclick={() => (confirming = true)}>Discard</button>
{#if confirming}
	<Confirm message={`Discard all ${count || $draft.changes} draft changes?`} confirmLabel="Confirm" onconfirm={discard} oncancel={() => (confirming = false)} />
{/if}
