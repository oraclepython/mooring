<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { answered, api, noRead, problemOf, type Problem } from '../../../lib/api/client';
	import { draftEtag } from '../../../lib/api/etag';
	import type { components } from '../../../lib/api/schema';
	import AddToBatch from '../../../lib/components/AddToBatch.svelte';
	import Confirm from '../../../lib/components/Confirm.svelte';
	import FieldError from '../../../lib/components/FieldError.svelte';
	import Pager from '../../../lib/components/Pager.svelte';
	import ProblemList from '../../../lib/components/ProblemList.svelte';
	import WriteAnswer from '../../../lib/components/WriteAnswer.svelte';
	import type { BatchOp } from '../../../lib/stores/batch';
	import RowActions from '../../../lib/components/RowActions.svelte';
	import StepActions from '../../../lib/components/StepActions.svelte';
	import StepBanner from '../../../lib/components/StepBanner.svelte';
	import { followed } from '../../../lib/follow.svelte';
	import { pagedList } from '../../../lib/paged.svelte';
	import { bodyOf, entityStep, stepState } from '../../../lib/stepedit';

	type Comment = components['schemas']['Comment'];
	type Req = components['schemas']['CommentRequest'];
	const POSITIONS = ['before', 'inline', 'trailing', 'section'] as const;
	const noEtag: Problem = { status: 0, title: 'The draft ETag could not be read; reload the page' };

	let result = $state<components['schemas']['WriteResult'] | null>(null);
	const list = pagedList<Comment>({
		names: () => ['q'],
		keep: ['step'],
		load: async ({ filters, offset, limit }) => {
			const { data, response, error } = await api.GET('/v1/comments', { params: { query: { ...(filters.q && { q: filters.q }), limit, offset } } });
			if (!data) return { rows: [], total: 0, problem: problemOf(response, error) };
			return { rows: data.comments ?? [], total: data.page?.total ?? data.comments?.length ?? 0, problem: null };
		}
	});
	let qTimer: ReturnType<typeof setTimeout> | undefined;
	const search = followed(() => ({ q: list.query.filters.q ?? '' }));
	function searched() {
		clearTimeout(qTimer);
		qTimer = setTimeout(() => {
			const q = search.inputs.q.trim();
			if (q === search.applied.q) return;
			search.apply({ q });
			list.go({ q }, 0, list.query.limit, true);
		}, 250);
	}
	onDestroy(() => clearTimeout(qTimer));

	// ?step=N: the queued comment step this page is editing (a POST fills the add form, a PATCH the edit row).
	const st = stepState();
	const own = entityStep(st);
	const stepId = own?.op.method === 'PATCH' ? decodeURIComponent(own.op.path.split('/').pop() ?? '') : null;
	let stepMissing = $state(false); // the PATCH names a comment that is not in the draft (it exists only in the batch)
	let stepDone = false;
	// The queued edit's comment when it is not on the page shown; it is the first row while it is edited.
	let extra = $state<Comment | null>(null);
	let stepProblem = $state<Problem | null>(null);
	async function fillStep() {
		if (!own || stepDone) return;
		stepDone = true;
		const b = bodyOf(own);
		if (own.op.method === 'POST') {
			adding = true;
			nf = { anchor: String(b.anchor ?? ''), position: String(b.position ?? 'before'), text: String(b.text ?? '') };
		} else if (own.op.method === 'PATCH') {
			let c = list.rows.find((x) => x.id === stepId);
			if (!c) {
				const r = await answered(api.GET('/v1/comments/{id}', { params: { path: { id: stepId ?? '' } } }), noRead);
				if (!r.data && r.response.status !== 404) {
					stepProblem = problemOf(r.response, r.error);
					stepDone = false; // tried again after the next read
					return;
				}
				extra = r.data ?? null;
				c = r.data;
			}
			stepProblem = null;
			stepMissing = !c;
			editId = c ? (c.id ?? null) : null;
			editText = typeof b.text === 'string' ? b.text : (c?.text ?? '');
			editPos = typeof b.position === 'string' ? b.position : (c?.position ?? '');
		}
	}
	$effect(() => {
		if (list.read && !list.problem && list.rows) untrack(() => void fillStep());
	});

	// Editing one comment (a comment's id changes with its text, so the list is reloaded after a write).
	let editId = $state<string | null>(null);
	let editText = $state('');
	let editPos = $state('');
	let editProblem = $state<Problem | null>(null);
	let busy = $state(false);
	const shown = $derived(extra && editId === extra.id ? [extra, ...list.rows.filter((c) => c.id !== extra?.id)] : list.rows);
	function startEdit(c: Comment) {
		editId = c.id ?? null;
		editText = c.text ?? '';
		editPos = c.position ?? '';
		editProblem = null;
	}
	const editOf = (c: Comment): Req => {
		const b: Req = {};
		if (editText !== (c.text ?? '')) b.text = editText;
		if (editPos !== (c.position ?? '')) b.position = editPos as Req['position'];
		return b;
	};
	const commentPath = (c: Comment) => `/v1/comments/${encodeURIComponent(c.id ?? '')}`;
	async function applyEdit(c: Comment) {
		if (busy) return;
		busy = true;
		const etag = await draftEtag();
		if (!etag) {
			editProblem = noEtag;
			busy = false;
			return;
		}
		const r = await answered(api.PATCH('/v1/comments/{id}', { params: { path: { id: c.id ?? '' }, header: { 'If-Match': etag } }, body: editOf(c) }));
		busy = false;
		if (!r.data) {
			editProblem = problemOf(r.response, r.error);
			return;
		}
		result = r.data;
		editId = null;
		extra = null;
		list.reload();
	}

	let deleting = $state<Comment | null>(null);
	let deleteProblem = $state<Problem | null>(null);
	async function remove(c: Comment) {
		deleting = null;
		const etag = await draftEtag();
		if (!etag) {
			deleteProblem = noEtag;
			return;
		}
		const r = await answered(api.DELETE('/v1/comments/{id}', { params: { path: { id: c.id ?? '' }, header: { 'If-Match': etag } } }));
		deleteProblem = problemOf(r.response, r.error);
		if (r.data) {
			result = r.data;
			if (extra?.id === c.id) extra = null;
			list.reload();
		}
	}

	let adding = $state(false);
	let nf = $state({ anchor: '', position: 'before', text: '' });
	let newProblem = $state<Problem | null>(null);
	const newBody = (): Req => ({ anchor: nf.anchor.trim(), position: nf.position as Req['position'], text: nf.text });
	async function create() {
		if (busy) return;
		busy = true;
		const etag = await draftEtag();
		if (!etag) {
			newProblem = noEtag;
			busy = false;
			return;
		}
		const r = await answered(api.POST('/v1/comments', { params: { header: { 'If-Match': etag } }, body: newBody() }));
		busy = false;
		if (!r.data) {
			newProblem = problemOf(r.response, r.error);
			return;
		}
		result = r.data;
		newProblem = null;
		adding = false;
		nf = { anchor: '', position: 'before', text: '' };
		list.reload();
	}
	const hit = (p: Problem | null, path: string) => {
		if (!p || p.status === 412) return null;
		const errors = (p.errors ?? []).filter((e) => e.path === path);
		return errors.length ? { ...p, errors } : null;
	};
	const loose = (p: Problem | null, paths: string[]) => (p && !(p.errors ?? []).some((e) => paths.includes(e.path ?? '')) ? p : null);
	const queueEdit = (c: Comment): BatchOp => ({ method: 'PATCH', path: commentPath(c), body: editOf(c), form: '/config/comments' });
</script>

<nav class="crumb"><span>Comments</span></nav>
<h1>Comments</h1>
<StepBanner {st} />
<ProblemList problem={list.problem} />
<ProblemList problem={stepProblem} />
<div class="bar">
	<label for="c-filter">Filter</label>
	<input id="c-filter" bind:value={search.inputs.q} oninput={searched} />
</div>

{#if own && stepMissing}
	<section class="grid">
		<p class="muted">That comment is not in the draft (it may exist only in the batch); the form is filled from the queued change alone.</p>
		<div class="field"><label for="s-text">Text</label><input id="s-text" class="mono" bind:value={editText} /></div>
		<div class="field"><label for="s-pos">Position</label><select id="s-pos" bind:value={editPos}><option value=""></option>{#each POSITIONS as p}<option value={p}>{p}</option>{/each}</select></div>
		<div class="buttons"><StepActions step={own} op={() => ({ method: 'PATCH', path: own.op.path, body: { ...(editText ? { text: editText } : {}), ...(editPos ? { position: editPos } : {}) }, form: '/config/comments' })} /></div>
	</section>
{/if}

{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
<WriteAnswer {result} />

<table>
	<thead><tr><th>Anchor</th><th>Position</th><th>Text</th><th>Actions</th></tr></thead>
	<tbody>
		{#each shown as c (c.id)}
			<tr>
				<td class="mono" title={c.anchor}>{c.anchor_label ?? c.anchor}</td>
				<td>{c.position}</td>
				{#if editId === c.id && !c.read_only}
					<td colspan="2">
						<div class="field">
							<label for="e-text">Text</label>
							<input id="e-text" class="mono" bind:value={editText} />
							<FieldError problem={hit(editProblem, 'text')} path="text" />
						</div>
						{#if c.position !== 'interior'}
							<div class="field">
								<label for="e-pos">Position</label>
								<select id="e-pos" bind:value={editPos}>{#each POSITIONS as p}<option value={p}>{p}</option>{/each}</select>
								<FieldError problem={hit(editProblem, 'position')} path="position" />
							</div>
						{/if}
						{#if loose(editProblem, ['text', 'position']) || editProblem?.status === 412}
							<FieldError problem={editProblem} path="" onreload={() => { editId = null; list.reload(); }} />
						{/if}
						<div class="buttons">
							{#if own}
								<StepActions step={own} op={() => queueEdit(c)} disabled={Object.keys(editOf(c)).length === 0} />
							{:else}
							<button class="primary" type="button" disabled={busy || Object.keys(editOf(c)).length === 0} onclick={() => applyEdit(c)}>Apply to draft</button>
							<AddToBatch op={() => queueEdit(c)} />
							<button type="button" onclick={() => (editId = null)}>Cancel</button>
							{/if}
						</div>
					</td>
				{:else}
					<td class="mono">{c.text}</td>
					<td>{#if !c.read_only}<RowActions what={`comment ${c.text ?? ''}`} onedit={() => startEdit(c)} ondelete={() => (deleting = c)} queue={() => ({ method: 'DELETE', path: commentPath(c) })} />{/if}</td>
				{/if}
			</tr>
		{/each}
	</tbody>
</table>
<Pager total={list.total} offset={list.query.offset} limit={list.query.limit} onpage={list.page} onsize={list.size} />
{#if adding}
	<form class="grid" onsubmit={(e) => { e.preventDefault(); void create(); }}>
		<div class="field">
			<label for="n-anchor">Anchor</label>
			<input id="n-anchor" class="mono" bind:value={nf.anchor} />
			<small class="hint">global; an entity id (host=…, subnet=…, …); &lt;id&gt;/fixed-address; &lt;id&gt;/hardware; &lt;id&gt;/else, &lt;id&gt;/elsif/N, &lt;id&gt;/cases/N, &lt;id&gt;/default; option:OWNER/NAME; statement:OWNER/TEXT. The API says which anchors and positions fit.</small>
			<FieldError problem={hit(newProblem, 'anchor')} path="anchor" />
		</div>
		<div class="field">
			<label for="n-pos">Position</label>
			<select id="n-pos" bind:value={nf.position}>{#each POSITIONS as p}<option value={p}>{p}</option>{/each}</select>
			<FieldError problem={hit(newProblem, 'position')} path="position" />
		</div>
		<div class="field">
			<label for="n-text">Text</label>
			<input id="n-text" class="mono" bind:value={nf.text} />
			<small class="hint">One line, starting with #.</small>
			<FieldError problem={hit(newProblem, 'text')} path="text" />
		</div>
		{#if loose(newProblem, ['anchor', 'position', 'text']) || newProblem?.status === 412}
			<FieldError problem={newProblem} path="" onreload={() => { newProblem = null; list.reload(); }} />
		{/if}
		<div class="buttons">
			{#if own}
				<StepActions step={own} op={() => ({ method: 'POST', path: '/v1/comments', body: newBody(), form: '/config/comments' })} />
			{:else}
			<button class="primary" type="submit" disabled={busy}>Apply to draft</button>
			<AddToBatch op={() => ({ method: 'POST', path: '/v1/comments', body: newBody(), form: '/config/comments' })} />
			<button type="button" onclick={() => (adding = false)}>Cancel</button>
			{/if}
		</div>
	</form>
{:else if !own}
	<button type="button" class="plus" onclick={() => { adding = true; newProblem = null; }}>+ comment</button>
{/if}
{#if deleting}
	{@const d = deleting}
	<Confirm message={`Delete comment ${d.text ?? ''}?`} confirmLabel="Delete" onconfirm={() => remove(d)} oncancel={() => (deleting = null)} />
{/if}

<style>
	.crumb, .muted { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
	.bar { display: flex; gap: 0.5rem; align-items: center; margin-bottom: 0.6rem; }
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; margin: 1rem 0; }
	td { vertical-align: middle; overflow-wrap: anywhere; }
	.plus { margin-top: 8px; }
	.field { display: grid; gap: 0.2rem; }
</style>
