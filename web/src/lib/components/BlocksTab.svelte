<script module lang="ts">
	import type { Problem } from '../api/client';
	/** sends a block write with the ETag of the read; null when it was saved */
	export type BlockWrite = (method: 'POST' | 'PATCH' | 'DELETE', path: string, etag: string, body?: unknown) => Promise<Problem | null>;
</script>

<script lang="ts">
	import { onMount } from 'svelte';
	import { answered as sure, api, noRead, problemOf } from '../api/client';
	import { entityCall } from '../api/entity';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import { branchPatch, nestedSteps } from '../blockbatch';
	import { KINDS, branchesOf, emptyBlock, fromBlock, fromBody, headerOf, withTexts, type BlockKind, type BlockModel } from '../blockform';
	import { batch } from '../stores/batch';
	import { bodyOf, rowOf, type Step } from '../stepedit';
	import AddToBatch from './AddToBatch.svelte';
	import RowActions from './RowActions.svelte';
	import BlockStep from './BlockStep.svelte';
	import BlockForm from './BlockForm.svelte';
	import BlocksView from './BlocksView.svelte';
	import Confirm from './Confirm.svelte';
	import ProblemList from './ProblemList.svelte';
	type Block = components['schemas']['Block'];

	let {
		base,
		ui,
		batchOnly = false,
		step,
		write
	}: {
		base: string;
		/** the app route of this tab: the form of the steps it queues */
		ui: string;
		/** the entity is only in the batch: the draft has no blocks of it */
		batchOnly?: boolean;
		/** the queued block step being edited (?step=N): only its form is shown */
		step: Step | null;
		write: BlockWrite;
	} = $props();

	let answered = $state(false);
	let blocks = $state<Block[] | null>(null);
	let etag = $state('');
	let version = $state(0);
	let loadProblem = $state<Problem | null>(null);
	let reading = $state(false);
	let busy = $state(false);
	let open = $state<{ mode: 'new' } | { mode: 'edit' | 'nested' | 'queued'; id: string } | null>(null);
	// The ETag is taken when Delete is clicked: the question is about the block as shown then.
	let asking = $state<{ block: Block; etag: string } | null>(null);
	let refused = $state<{ id: string; problem: Problem } | null>(null);
	/** a refusal that has no form or card to stand at */
	let late = $state<Problem | null>(null);
	let changing = $state(false);
	let retried = false;
	const missing = $derived(batchOnly && loadProblem?.status === 404);
	const shown = $derived(missing ? [] : blocks);
	/** what the last Add to batch answered; its form is closed by then */
	let note = $state<{ n: number; warnings: { check: string; message: string }[] } | null>(null);

	// The id of a queued create, asked for while its form is open. Only the latest kind's answer counts.
	let newId = $state<string | null>(null);
	let idProblem = $state<Problem | null>(null);
	let asked = 0;
	async function ask(kind: BlockKind) {
		const mine = ++asked;
		newId = idProblem = null;
		const r = await sure(api.POST('/v1/ids', { body: { kind } }), noRead);
		if (mine !== asked) return;
		if (r.data?.id) newId = r.data.id;
		else idProblem = problemOf(r.response, r.error) ?? { status: 0, title: 'No id could be had for the new block' };
	}

	const added = (form: typeof open) => (warnings: { check: string; message: string }[]) => {
		note = { n: $batch.length, warnings };
		if (open === form) leave();
	};

	// A closed form hands the focus back to the button that opened it, once that can take it.
	const opener = (o: NonNullable<typeof open>) => (o.mode === 'new' ? 'new' : `${o.mode}:${o.id}`);
	let back = $state<string | null>(null);
	function leave() {
		if (open) back = opener(open);
		open = null;
	}

	const ID = /^[a-z0-9-]+=[0-9a-f-]+$/;
	const headerOfModel = (m: BlockModel) => (m.kind === 'on' ? m.events.join(' or ') : m.kind === 'define' ? m.name : m.expr);
	// The queued steps of this tab. Bodies and forms come from localStorage.
	const queued = $derived(
		$batch.flatMap((op, n) => {
			if (!op.form || new URL(op.form, 'http://x').pathname !== ui) return [];
			const s = { n, op, form: op.form };
			if (rowOf(s)?.kind !== 'block') return [];
			const href = `${op.form}&step=${n}`;
			if (op.method === 'POST') {
				const body = bodyOf(s);
				const kind = KINDS.find((k) => k === body.kind);
				const m = kind ? fromBody(kind, body) : null;
				const id = typeof body.id === 'string' && ID.test(body.id) ? body.id : null;
				return [{ n, href, create: true, kind: kind ?? '', header: m ? headerOfModel(m) : '', parent: m && id ? { id, branches: branchesOf(m) } : null }];
			}
			const id = op.path.slice(op.path.lastIndexOf('/') + 1);
			return [{ n, href, create: false, kind: ID.test(id) ? id.slice(0, id.indexOf('=')) : '', header: id, parent: null }];
		})
	);

	// The form inside a queued block goes with its step, which another browser tab may remove.
	const formOpen = $derived(open !== null && !(open.mode === 'queued' && !queued.some((s) => s.parent?.id === (open as { id: string }).id)));
	const off = $derived(formOpen || busy || reading);
	$effect(() => {
		if (!back || off) return;
		(document.querySelector<HTMLElement>(`[data-opens="${back}"]`) ?? document.querySelector<HTMLElement>('[data-opens="new"]'))?.focus();
		back = null;
	});

	// Only the latest read may apply.
	let seq = 0;
	async function load() {
		const mine = ++seq;
		reading = true;
		const { data, response, error } = await entityCall('GET', `${base}/blocks`);
		if (mine !== seq) return;
		reading = false;
		answered = true;
		refused = null;
		loadProblem = problemOf(response, error);
		if (data) {
			blocks = (data as { blocks?: Block[] }).blocks ?? [];
			etag = response.headers.get('ETag') ?? '';
			version++;
		} else {
			blocks = null;
			etag = '';
		}
	}
	onMount(() => void load());

	function reload() {
		leave();
		note = null;
		retried = false;
		changing = false;
		void load();
	}
	// A nested block is newer or older than the list. An open form is left alone: its write gets 412.
	function stale() {
		if (reading || busy || open) return;
		if (retried) changing = true;
		else {
			retried = true;
			void load();
		}
	}
	async function send(method: 'POST' | 'PATCH' | 'DELETE', path: string, read: string, body?: unknown): Promise<Problem | null> {
		busy = true;
		late = null;
		note = null;
		try {
			const p = await write(method, path, read, body);
			if (!p) reload();
			return p;
		} finally {
			busy = false;
		}
	}
	async function submit(method: 'POST' | 'PATCH', path: string, body: Record<string, unknown>) {
		const form = open;
		const p = await send(method, path, etag, body);
		if (p && open !== form) late = p;
		return p;
	}
	async function remove() {
		if (!asking) return;
		const { block, etag: read } = asking;
		asking = null;
		refused = null;
		const p = await send('DELETE', `/v1/blocks/${idPath(block.id!)}`, read);
		if (p?.status === 412) {
			late = { status: 412, title: 'The draft changed since this block was read; nothing was deleted. The list is read again' };
			reload();
		} else if (p) refused = { id: block.id!, problem: p };
	}
	function show(next: NonNullable<typeof open>) {
		refused = null;
		late = null;
		note = null;
		open = next;
	}
	const plain = (b: Block) => `${b.kind} block ${headerOf(b)}`;
	// Buttons of blocks that read the same are numbered. Nested blocks are loaded by their cards only, so they are not counted.
	const whatOf = (b: Block) => {
		const what = plain(b);
		const same = (shown ?? []).filter((x) => plain(x) === what);
		const at = same.findIndex((x) => x.id === b.id);
		return same.length > 1 && at >= 0 ? `${what} (${at + 1} of ${same.length})` : what;
	};
	// keys of a patch that leave a block's nested blocks where they are
	const KEEPS = ['expr', 'events', 'name', 'params'];
</script>

{#snippet controls(b: Block)}
	{@const what = whatOf(b)}
	<RowActions {what} opens={`edit:${b.id}`} disabled={off} onedit={() => show({ mode: 'edit', id: b.id! })} ondelete={() => { note = null; asking = { block: b, etag }; }} queue={() => ({ method: 'DELETE', path: `/v1/blocks/${idPath(b.id!)}` })} ifMatch={etag} onreload={reload} onadded={() => (note = null)}>
		{#if branchesOf(fromBlock(b)).length}
			<button type="button" data-opens={`nested:${b.id}`} aria-label={`Add a block inside ${what}`} disabled={off} onclick={() => show({ mode: 'nested', id: b.id! })}>+ nested block</button>
		{/if}
	</RowActions>
{/snippet}

{#snippet queueCreate(path: string, body: () => Record<string, unknown>, lock: (on: boolean) => void, off: boolean)}
	<AddToBatch onreload={reload} reloadLabel="Reload (drops what you typed)" onbusy={lock} ifMatch={etag || undefined} disabled={off || !newId} op={() => ({ method: 'POST', path, body: { ...body(), id: newId }, form: `${ui}?edit=block` })} onadded={added(open)} />
	<ProblemList problem={idProblem} />
{/snippet}

{#snippet form(b: Block)}
	{#key `${b.id} ${version}`}
		{@const held = nestedSteps($batch, b.id!)}
		<BlockForm initial={fromBlock(b)} was={fromBlock(b)} {held} apply={(body) => submit('PATCH', `/v1/blocks/${idPath(b.id!)}`, body)} oncancel={leave} focus onreload={reload}>
			{#snippet extra({ body, unchanged, conflict, busy: applying, lock })}
				<!-- the change is sent whole: a block queued inside is not in it, so the API would refuse the batch -->
				{@const drops = held.length > 0 && Object.keys(body()).some((k) => !KEEPS.includes(k))}
				<AddToBatch onreload={reload} reloadLabel="Reload (drops what you typed)" onbusy={lock} ifMatch={etag} disabled={unchanged || conflict || drops || applying} op={() => ({ method: 'PATCH', path: `/v1/blocks/${idPath(b.id!)}`, body: body(), form: `${ui}?edit=block:${b.id}` })} onadded={added(open)} />
				{#if drops && !conflict}
					<div class="error field-error" role="alert">Step {held[0].n + 1} of the batch puts a block inside this one; remove that step first, queue this change, then queue it again</div>
				{/if}
			{/snippet}
		</BlockForm>
	{/key}
{/snippet}

{#snippet below(b: Block)}
	{#if open?.mode === 'nested' && open.id === b.id}
		{#key `${b.id} ${version}`}
			<BlockForm initial={emptyBlock('if')} kinds branches={withTexts(branchesOf(fromBlock(b)), b)} apply={(body) => submit('POST', `/v1/blocks/${idPath(b.id!)}/blocks`, body)} oncancel={leave} focus onreload={reload} onkind={ask}>
				{#snippet extra({ body, branch, busy: applying, lock })}
					{@const moved = branch === '' ? null : branchPatch($batch, b.id!)}
					{@render queueCreate(`/v1/blocks/${idPath(b.id!)}/blocks`, body, lock, applying || moved !== null)}
					{#if moved !== null}
						<div class="error field-error" role="alert">Step {moved + 1} of the batch changes the branches of this block; stage the batch first, or remove that step</div>
					{/if}
				{/snippet}
			</BlockForm>
		{/key}
	{/if}
	{#if refused && refused.id === b.id}<ProblemList problem={refused.problem} />{/if}
{/snippet}

{#if step}
	{#key step}<BlockStep {step} />{/key}
{:else}
	<ProblemList problem={missing ? null : loadProblem} />
	<ProblemList problem={late} />
	{#if changing}
		<div class="problems" role="alert">The draft is changing; reload the page <button type="button" onclick={reload}>Reload</button></div>
	{/if}
	{#if note}
		<div role="status">
			<p>Added to the batch as step {note.n}</p>
			{#if note.warnings.length}
				<ul class="warn">
					{#each note.warnings as w}<li>{w.check}: {w.message}</li>{/each}
				</ul>
			{/if}
		</div>
	{/if}
	{#if !answered}
		<p class="muted" role="status">Loading…</p>
	{:else if shown}
		{#key version}
			<BlocksView blocks={shown} {etag} ui={{ controls, form, below, editing: open?.mode === 'edit' ? open.id : null, stale }} />
		{/key}
		{#if open?.mode === 'new'}
			{#key version}
				<BlockForm initial={emptyBlock('if')} kinds apply={missing ? undefined : (body) => submit('POST', `${base}/blocks`, body)} oncancel={leave} focus onreload={reload} onkind={ask}>
					{#snippet extra({ body, busy: applying, lock })}{@render queueCreate(`${base}/blocks`, body, lock, applying)}{/snippet}
				</BlockForm>
			{/key}
		{:else}
			<button type="button" data-opens="new" disabled={off} onclick={() => show({ mode: 'new' })}>+ block</button>
		{/if}
	{/if}
	{#if queued.length}
		<ul class="queued">
			{#each queued as s (s.n)}
				<li>
					{#if s.create}
						Step {s.n + 1} (only in the batch): new {s.kind} block <code>{s.header}</code>
					{:else}
						Step {s.n + 1} changes {s.kind} block <code>{s.header}</code>
					{/if}
					<a href={s.href}>Edit step {s.n + 1}</a>
					{#if s.parent?.branches.length}
						<button type="button" data-opens={`queued:${s.parent.id}`} aria-label={`Add a block inside step ${s.n + 1}`} disabled={off} onclick={() => show({ mode: 'queued', id: s.parent!.id })}>+ nested block</button>
						{#if open?.mode === 'queued' && open.id === s.parent.id}
							<!-- its parent is not in the draft: it can only be queued -->
							<BlockForm initial={emptyBlock('if')} kinds branches={s.parent.branches} oncancel={leave} focus onkind={ask}>
								{#snippet extra({ body, lock })}{@render queueCreate(`/v1/blocks/${s.parent!.id}/blocks`, body, lock, false)}{/snippet}
							</BlockForm>
						{/if}
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
{/if}
{#if asking}
	<Confirm message={`Delete this ${asking.block.kind} block with everything in it?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (asking = null)} />
{/if}

<style>
	.muted { color: var(--muted); }
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.queued { list-style: none; padding: 0; }
	.queued li { padding: 4px 0; }
</style>
