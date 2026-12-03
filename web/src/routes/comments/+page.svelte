<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import { draftEtag } from '../../lib/api/etag';
	import type { components } from '../../lib/api/schema';
	import AddToBatch from '../../lib/components/AddToBatch.svelte';
	import Confirm from '../../lib/components/Confirm.svelte';
	import FieldError from '../../lib/components/FieldError.svelte';
	import ProblemList from '../../lib/components/ProblemList.svelte';
	import WriteAnswer from '../../lib/components/WriteAnswer.svelte';
	import type { BatchOp } from '../../lib/stores/batch';

	type Comment = components['schemas']['Comment'];
	type Req = components['schemas']['CommentRequest'];
	const POSITIONS = ['before', 'inline', 'trailing', 'section'] as const;
	const noEtag: Problem = { status: 0, title: 'The draft ETag could not be read; reload the page' };

	let comments = $state<Comment[]>([]);
	let loadProblem = $state<Problem | null>(null);
	let filter = $state('');
	let result = $state<components['schemas']['WriteResult'] | null>(null);
	let shown = $derived(comments.filter((c) => `${c.anchor ?? ''} ${c.text ?? ''}`.toLowerCase().includes(filter.trim().toLowerCase())));

	async function load() {
		const { data, response, error } = await api.GET('/v1/comments');
		loadProblem = problemOf(response, error);
		if (data) comments = data.comments ?? [];
	}
	$effect(() => {
		void load();
	});

	// Editing one comment (a comment's id changes with its text, so the list is reloaded after a write).
	let editId = $state<string | null>(null);
	let editText = $state('');
	let editPos = $state('');
	let editProblem = $state<Problem | null>(null);
	let busy = $state(false);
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
		const r = await api.PATCH('/v1/comments/{id}', { params: { path: { id: c.id ?? '' }, header: { 'If-Match': etag } }, body: editOf(c) });
		busy = false;
		if (!r.data) {
			editProblem = problemOf(r.response, r.error);
			return;
		}
		result = r.data;
		editId = null;
		await load();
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
		const r = await api.DELETE('/v1/comments/{id}', { params: { path: { id: c.id ?? '' }, header: { 'If-Match': etag } } });
		deleteProblem = problemOf(r.response, r.error);
		if (r.data) {
			result = r.data;
			await load();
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
		const r = await api.POST('/v1/comments', { params: { header: { 'If-Match': etag } }, body: newBody() });
		busy = false;
		if (!r.data) {
			newProblem = problemOf(r.response, r.error);
			return;
		}
		result = r.data;
		newProblem = null;
		adding = false;
		nf = { anchor: '', position: 'before', text: '' };
		await load();
	}
	const hit = (p: Problem | null, path: string) => {
		if (!p || p.status === 412) return null;
		const errors = (p.errors ?? []).filter((e) => e.path === path);
		return errors.length ? { ...p, errors } : null;
	};
	const loose = (p: Problem | null, paths: string[]) => (p && !(p.errors ?? []).some((e) => paths.includes(e.path ?? '')) ? p : null);
	const queueEdit = (c: Comment): BatchOp => ({ method: 'PATCH', path: commentPath(c), body: editOf(c) });
</script>

<nav class="crumb"><span>Comments</span></nav>
<h1>Comments</h1>
<ProblemList problem={loadProblem} />
<div class="bar">
	<label for="c-filter">Filter</label>
	<input id="c-filter" bind:value={filter} />
	<button type="button" onclick={() => (adding = !adding)}>+ Comment</button>
</div>

{#if adding}
	<form class="grid" onsubmit={(e) => { e.preventDefault(); void create(); }}>
		<div class="field">
			<label for="n-anchor">Anchor</label>
			<input id="n-anchor" class="mono" bind:value={nf.anchor} />
			<small class="hint">global; reservation:HOST; subnet:NETWORK_PREFIX; pool:LOW-HIGH; key:NAME; zone:NAME; shared-network:NAME; group:ID; class:NAME; option_definition:SPACE.NAME; option_space:NAME; option:OWNER/NAME; statement:OWNER/TEXT; block:ID. The API says which anchors and positions fit.</small>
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
			<FieldError problem={newProblem} path="" onreload={() => { newProblem = null; void load(); }} />
		{/if}
		<div class="buttons">
			<button class="primary" type="submit" disabled={busy}>Create in draft</button>
			<AddToBatch op={() => ({ method: 'POST', path: '/v1/comments', body: newBody() })} />
		</div>
	</form>
{/if}

{#if deleteProblem}<ProblemList problem={deleteProblem} />{/if}
<WriteAnswer {result} />

<table>
	<thead><tr><th>Anchor</th><th>Position</th><th>Text</th><th>Actions</th></tr></thead>
	<tbody>
		{#each shown as c (c.id)}
			<tr>
				<td class="mono">{c.anchor}</td>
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
							<FieldError problem={editProblem} path="" onreload={() => { editId = null; void load(); }} />
						{/if}
						<div class="buttons">
							<button class="primary" type="button" disabled={busy || Object.keys(editOf(c)).length === 0} onclick={() => applyEdit(c)}>Apply to draft</button>
							<AddToBatch op={() => queueEdit(c)} />
							<button type="button" onclick={() => (editId = null)}>Cancel</button>
						</div>
					</td>
				{:else}
					<td class="mono">{c.text}</td>
					<td class="buttons">
						{#if !c.read_only}
							<button type="button" onclick={() => startEdit(c)}>Edit</button>
							<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: commentPath(c) })} />
							<button type="button" class="danger" onclick={() => (deleting = c)}>Delete…</button>
						{/if}
					</td>
				{/if}
			</tr>
		{/each}
	</tbody>
</table>
{#if deleting}
	{@const d = deleting}
	<Confirm message={`Delete comment ${d.text ?? ''}?`} confirmLabel="Delete" onconfirm={() => remove(d)} oncancel={() => (deleting = null)} />
{/if}

<style>
	.crumb { color: var(--muted); }
	.mono { font-family: ui-monospace, monospace; }
	th { text-align: left; }
	.bar { display: flex; gap: 0.5rem; align-items: center; margin-bottom: 0.6rem; }
	.grid { display: grid; gap: 0.6rem; max-width: 40rem; margin-bottom: 1rem; }
	.field { display: grid; gap: 0.2rem; }
	.buttons { display: flex; gap: 0.5rem; align-items: center; }
	.danger { color: var(--error); }
</style>
