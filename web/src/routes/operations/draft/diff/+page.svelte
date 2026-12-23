<script lang="ts">
	import { api, problemOf, type Problem } from '../../../../lib/api/client';
	import { draftEtag } from '../../../../lib/api/etag';
	import { refreshDrift } from '../../../../lib/stores/drift';
	import { untrack } from 'svelte';
	import { draft, refreshDraft } from '../../../../lib/stores/draft';
	import DiffView from '../../../../lib/components/DiffView.svelte';
	import Confirm from '../../../../lib/components/Confirm.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';

	let text = $state('');
	let semantic = $state<NonNullable<Awaited<ReturnType<typeof load>>>['semantic']>([]);
	let problem = $state<Problem | null>(null);
	let confirming = $state(false);

	async function load() {
		const { data, response, error } = await api.GET('/v1/draft/diff');
		if (data) {
			problem = null;
			return data;
		}
		problem = problemOf(response, error);
		return null;
	}
	let asked = 0;
	async function show() {
		const mine = ++asked;
		const [d] = await Promise.all([load(), refreshDraft()]);
		if (mine !== asked) return; // the draft moved again: a later read has the say
		text = d?.text ?? '';
		semantic = d?.semantic ?? [];
	}
	// On opening, and whenever the draft moved, here or elsewhere.
	const key = $derived($draft.key);
	$effect(() => {
		void key;
		untrack(() => void show());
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
			void refreshDraft();
			void refreshDrift();
		}
	}
</script>

<h1>Draft diff</h1>
<ProblemList {problem} />
<DiffView {text} {semantic} />
<button class="danger" disabled={$draft.changes === 0} onclick={() => (confirming = true)}>Discard</button>
{#if confirming}
	<Confirm message={`Discard all ${$draft.changes} draft changes?`} confirmLabel="Confirm" onconfirm={discard} oncancel={() => (confirming = false)} />
{/if}
