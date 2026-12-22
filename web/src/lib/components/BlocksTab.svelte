<script module lang="ts">
	import type { Problem } from '../api/client';
	/** sends a block write with the ETag of the read; null when it was saved */
	export type BlockWrite = (method: 'POST' | 'PATCH' | 'DELETE', path: string, etag: string, body?: unknown) => Promise<Problem | null>;
</script>

<script lang="ts">
	import { onMount } from 'svelte';
	import { problemOf } from '../api/client';
	import { entityCall } from '../api/entity';
	import { idPath } from '../api/paths';
	import type { components } from '../api/schema';
	import { branchesOf, emptyBlock, fromBlock, headerOf } from '../blockform';
	import BlockForm from './BlockForm.svelte';
	import BlocksView from './BlocksView.svelte';
	import Confirm from './Confirm.svelte';
	import ProblemList from './ProblemList.svelte';
	type Block = components['schemas']['Block'];

	let { base, write }: { base: string; write: BlockWrite } = $props();

	let answered = $state(false);
	let blocks = $state<Block[] | null>(null);
	let etag = $state('');
	let version = $state(0);
	let loadProblem = $state<Problem | null>(null);
	let reading = $state(false);
	let busy = $state(false);
	let open = $state<{ mode: 'new' } | { mode: 'edit' | 'nested'; id: string } | null>(null);
	// The ETag is taken when Delete is clicked: the question is about the block as shown then.
	let asking = $state<{ block: Block; etag: string } | null>(null);
	let refused = $state<{ id: string; problem: Problem } | null>(null);
	/** a refusal that has no form or card to stand at */
	let late = $state<Problem | null>(null);
	let changing = $state(false);
	let retried = false;
	const off = $derived(open !== null || busy || reading);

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
		} else blocks = null;
	}
	onMount(() => void load());

	function reload() {
		open = null;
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
		open = next;
	}
	const whatOf = (b: Block) => `${b.kind} block ${headerOf(b)}`;
	const close = () => (open = null);
</script>

{#snippet controls(b: Block)}
	{@const what = whatOf(b)}
	<button type="button" aria-label={`Edit ${what}`} disabled={off} onclick={() => show({ mode: 'edit', id: b.id! })}>✎</button>
	<button type="button" aria-label={`Delete ${what}`} disabled={off} onclick={() => (asking = { block: b, etag })}>✕</button>
	{#if branchesOf(fromBlock(b)).length}
		<button type="button" aria-label={`Add a block inside ${what}`} disabled={off} onclick={() => show({ mode: 'nested', id: b.id! })}>+ nested block</button>
	{/if}
{/snippet}

{#snippet form(b: Block)}
	{#key `${b.id} ${version}`}
		<BlockForm initial={fromBlock(b)} was={fromBlock(b)} apply={(body) => submit('PATCH', `/v1/blocks/${idPath(b.id!)}`, body)} oncancel={close} onreload={reload} />
	{/key}
{/snippet}

{#snippet below(b: Block)}
	{#if open?.mode === 'nested' && open.id === b.id}
		{#key `${b.id} ${version}`}
			<BlockForm initial={emptyBlock('if')} kinds branches={branchesOf(fromBlock(b))} apply={(body) => submit('POST', `/v1/blocks/${idPath(b.id!)}/blocks`, body)} oncancel={close} onreload={reload} />
		{/key}
	{/if}
	{#if refused && refused.id === b.id}<ProblemList problem={refused.problem} />{/if}
{/snippet}

<ProblemList problem={loadProblem} />
<ProblemList problem={late} />
{#if changing}
	<div class="problems" role="alert">The draft is changing; reload the page <button type="button" onclick={reload}>Reload</button></div>
{/if}
{#if !answered}
	<p class="muted" role="status">Loading…</p>
{:else if blocks}
	{#key version}
		<BlocksView {blocks} {etag} ui={{ controls, form, below, editing: open?.mode === 'edit' ? open.id : null, stale }} />
	{/key}
	{#if open?.mode === 'new'}
		{#key version}
			<BlockForm initial={emptyBlock('if')} kinds apply={(body) => submit('POST', `${base}/blocks`, body)} oncancel={close} onreload={reload} />
		{/key}
	{:else}
		<button type="button" disabled={off} onclick={() => show({ mode: 'new' })}>+ block</button>
	{/if}
{/if}
{#if asking}
	<Confirm message={`Delete this ${asking.block.kind} block with everything in it?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (asking = null)} />
{/if}

<style>
	.muted { color: var(--muted); }
</style>
