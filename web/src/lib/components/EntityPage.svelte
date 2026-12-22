<script module lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '../api/schema';
	import type { Problem } from '../api/client';
	import type { BatchOp } from '../stores/batch';
	import type { Step } from '../stepedit';
	type Option = components['schemas']['Option'];
	type Statement = components['schemas']['Statement'];
	export type Entity = Record<string, unknown> & { id: string; options?: Option[]; statements?: Statement[]; other?: { kind: string; text: string }[] };
	export type GeneralCtx = {
		entity: Entity | null;
		created: Record<string, unknown> | null;
		apply: (body: Record<string, unknown>) => Promise<Problem | null>;
		patchOp: (body: Record<string, unknown>) => BatchOp;
		step: Step | null;
		reload: () => void;
		deleteControls: Snippet;
	};
	export type TabCtx = {
		tab: string;
		entity: Entity | null;
		reload: () => void;
		/** reads the entity again without starting the forms anew */
		refresh: () => void;
	};
</script>

<script lang="ts">
	import { untrack } from 'svelte';
	import Subject from './Subject.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { problemOf } from '../api/client';
	import { entityCall } from '../api/entity';
	import { draftEtag } from '../api/etag';
	import { idPath } from '../api/paths';
	import Confirm from './Confirm.svelte';
	import OptionsEditor from './OptionsEditor.svelte';
	import type { OptionBody } from './OptionsEditor.svelte';
	import ProblemList from './ProblemList.svelte';
	import StatementsEditor from './StatementsEditor.svelte';
	import type { StatementBody } from './StatementsEditor.svelte';
	import AddToBatch from './AddToBatch.svelte';
	import { batch } from '../stores/batch';
	import { entityStep, rowOf, rowStep, stepState } from '../stepedit';
	import StepBanner from './StepBanner.svelte';
	import BatchOnly from './BatchOnly.svelte';
	import HistoryList from './HistoryList.svelte';
	import HandMark from './HandMark.svelte';
	import Tabs from './Tabs.svelte';
	import BlocksTab from './BlocksTab.svelte';
	import OtherItems from './OtherItems.svelte';
	import type { Scope } from '../stores/catalogue';

	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];

	let {
		collection,
		uiBase,
		noun,
		tabs,
		tabLabels = {},
		scope,
		title,
		crumb,
		badge,
		subtitle,
		headerDelete = false,
		count,
		editsQueued = false,
		deleteTo,
		general,
		tab: tabBody
	}: {
		collection: string;
		uiBase: string;
		noun: string;
		tabs: string[];
		tabLabels?: Record<string, string>;
		scope?: Scope;
		title: (e: Entity | null, created: Record<string, unknown> | null) => string;
		crumb: Snippet<[Entity | null, Record<string, unknown> | null]>;
		/** after the title, inside the h1 (e.g. a status chip) */
		badge?: Snippet<[Entity]>;
		/** a line under the h1 */
		subtitle?: Snippet<[Entity]>;
		/** Delete sits in the header, on every tab, instead of in the form */
		headerDelete?: boolean;
		/** the count shown on a tab; undefined: none. Options and Statements count by themselves. */
		count?: (tab: string, e: Entity | null) => number | undefined;
		/** a queued step of an entity that is only in the batch opens in the form instead of the "only in the batch" note */
		editsQueued?: boolean;
		deleteTo: (e: Entity | null) => string;
		general: Snippet<[GeneralCtx]>;
		tab?: Snippet<[TabCtx]>;
	} = $props();

	const id = $derived(page.params.id ?? '');
	const tab = $derived(page.params.tab ?? 'general');
	const base = $derived(`/v1/${collection}/${idPath(id)}`);
	let entity = $state<Entity | null>(null);
	let loadProblem = $state<Problem | null>(null);
	let answer = $state<{ effects: Effect[]; warnings: Finding[]; tab: string } | null>(null);
	let reloads = $state(0);
	let confirming = $state(false);
	let deleting = $state(false);
	let deleteProblem = $state<Problem | null>(null);
	let left = $state<{ name: string; problem: Problem } | null>(null);

	// Only the latest GET for the current id may apply; an older or other-id answer is dropped.
	let loadSeq = 0;
	let epoch = 0;
	async function load() {
		const seq = ++loadSeq;
		const { data, response, error } = await entityCall('GET', base);
		if (seq !== loadSeq) return;
		loadProblem = problemOf(response, error);
		if (data) entity = data as Entity;
	}
	// A different entity starts fresh: nothing of the previous one stays on the page.
	$effect.pre(() => {
		void id;
		loadSeq++;
		epoch++;
		entity = null;
		loadProblem = null;
		answer = null;
		deleteProblem = null;
		confirming = false;
		deleting = false;
	});
	$effect(() => {
		void id;
		void load();
	});
	// An answer waits on the tab its write was made on and is gone once that tab is left.
	let shownTab = untrack(() => tab);
	// counts tab changes: a form that was left is gone, even when its tab is shown again
	let visit = 0;
	$effect(() => {
		const was = shownTab;
		shownTab = tab;
		if (was !== tab) visit++;
		if (was !== tab && untrack(() => answer?.tab) === was) answer = null;
	});
	function reload() {
		answer = null;
		reloads++;
		void load();
	}
	const noEtag: Problem = { status: 0, title: 'The draft ETag could not be read; reload the page' };

	type Origin = { epoch: number; tab: string; name: string };
	const origin = (): Origin => ({ epoch, tab, name: heading });
	// Fields only a GET carries: kept over a write's answer.
	const readOnlyFields = ['last_change', 'lifecycle', 'usage'];

	function take(data: unknown, response: Response, error: unknown, at: Origin): Problem | null {
		const p = data ? null : (problemOf(response, error) ?? { status: response.status, title: 'The API sent an empty answer; reload and check' });
		if (at.epoch !== epoch) {
			if (p) left = { name: at.name, problem: p };
			return p;
		}
		if (p) return p;
		loadSeq++; // a GET sent before this write is older than its answer
		loadProblem = null;
		deleteProblem = null;
		const w = data as Entity & { effects?: Effect[]; warnings?: Finding[] };
		const kept = Object.fromEntries(readOnlyFields.filter((k) => !(k in w) && entity?.[k] !== undefined).map((k) => [k, entity![k]]));
		entity = { ...w, ...kept };
		answer = { effects: w.effects ?? [], warnings: w.warnings ?? [], tab: at.tab };
		return null;
	}
	async function write(method: 'PATCH' | 'PUT' | 'POST' | 'DELETE', path: string, body?: unknown): Promise<Problem | null> {
		const at = origin();
		const etag = await draftEtag();
		if (!etag) {
			if (at.epoch !== epoch) left = { name: at.name, problem: noEtag };
			return noEtag;
		}
		const r = await entityCall(method, path, { etag, body });
		return take(r.data, r.response, r.error, at);
	}
	async function apply(body: Record<string, unknown>) {
		const e = epoch;
		const p = await write('PATCH', base, body);
		if (!p && e === epoch) reloads++;
		return p;
	}
	async function remove() {
		confirming = false;
		if (deleting) return;
		deleting = true;
		const at = origin();
		try {
			const path = base;
			const target = deleteTo(entity);
			const etag = await draftEtag();
			if (!etag) {
				if (at.epoch !== epoch) left = { name: at.name, problem: noEtag };
				else deleteProblem = noEtag;
				return;
			}
			const r = await entityCall('DELETE', path, { etag });
			const p = problemOf(r.response, r.error);
			if (at.epoch !== epoch) {
				if (p) left = { name: at.name, problem: p };
				return;
			}
			deleteProblem = p;
			if (!p) await goto(target);
		} finally {
			if (at.epoch === epoch) deleting = false;
		}
	}
	const setOption = (name: string, body: OptionBody) => write('PUT', `${base}/options/${encodeURIComponent(name)}`, body);
	const deleteOption = (name: string) => write('DELETE', `${base}/options/${encodeURIComponent(name)}`);
	const addStatement = (body: StatementBody, replace?: string) => write('POST', `${base}/statements`, { ...body, ...(replace ? { replace } : {}) });
	const deleteStatement = (body: StatementBody) => write('DELETE', `${base}/statements`, body);

	async function blockWrite(method: 'POST' | 'PATCH' | 'DELETE', path: string, etag: string, body?: unknown): Promise<Problem | null> {
		const at = origin();
		const seen = visit;
		const r = await entityCall(method, path, { etag, body });
		const p = r.data ? null : (problemOf(r.response, r.error) ?? { status: r.response.status, title: 'The API sent an empty answer; reload and check' });
		if (p) {
			if (at.epoch !== epoch || at.tab !== tab || seen !== visit) left = { name: at.name, problem: p };
			return p;
		}
		if (at.epoch !== epoch) return null;
		const w = r.data as { effects?: Effect[]; warnings?: Finding[] };
		answer = { effects: w.effects ?? [], warnings: w.warnings ?? [], tab: at.tab };
		return null;
	}
	const tabItems = $derived(
		tabs.map((t) => ({
			label: tabLabels[t] ?? t[0].toUpperCase() + t.slice(1),
			href: `${uiBase}/${idPath(id)}/${t}`,
			...(t === 'options' ? { count: entity?.options?.length ?? 0 } : t === 'statements' ? { count: entity?.statements?.length ?? 0 } : count?.(t, entity) !== undefined ? { count: count(t, entity) } : {})
		}))
	);

	const st = $derived(stepState());
	const own = $derived(entityStep(st));
	const row = $derived(rowStep(st));
	const form = $derived(`${uiBase}/${idPath(id)}/general`);
	// An entity created by a queued step (POST with this id) has no GET yet; the page edits it through further steps.
	const created = $derived.by(() => {
		const n = $batch.findIndex((o) => o.method === 'POST' && o.path === `/v1/${collection}` && (o.body as { id?: unknown } | undefined)?.id === id);
		return n < 0 ? null : { n, body: $batch[n].body as Record<string, unknown> };
	});
	const heading = $derived(title(entity, created?.body ?? null) || id);
	const patchOp = (body: Record<string, unknown>): BatchOp => ({ method: 'PATCH', path: base, body, form });
	function optionOp(kind: 'set' | 'delete', name: string, body?: OptionBody): BatchOp {
		const path = `${base}/options/${encodeURIComponent(name)}`;
		return kind === 'set' ? { method: 'PUT', path, body: { ...body }, form: `${uiBase}/${idPath(id)}/options?edit=option:${encodeURIComponent(name)}` } : { method: 'DELETE', path };
	}
	function statementOp(kind: 'add' | 'delete', body: StatementBody, replace?: string): BatchOp {
		return { method: kind === 'add' ? 'POST' : 'DELETE', path: `${base}/statements`, body: kind === 'add' ? { ...body, ...(replace ? { replace } : {}) } : body, ...(kind === 'add' ? { form: `${uiBase}/${idPath(id)}/statements?edit=statement` } : {}) };
	}
	const builtIn = ['general', 'options', 'statements', 'blocks', 'other', 'history'];
</script>

{#snippet deleteControls()}
	<AddToBatch label="Add delete to batch" op={() => ({ method: 'DELETE', path: base })} />
	<button type="button" class="danger" disabled={deleting} onclick={() => (confirming = true)}>Delete…</button>
{/snippet}

{#snippet batchNote(n: number)}
	<p class="muted" role="status">This {noun} exists only in the batch (step {n + 1}); steps queued here apply after it</p>
{/snippet}

{#key id}
<nav class="crumb">{@render crumb(entity, created?.body ?? null)}{' '}<span>{heading}</span></nav>
<header class="head">
	<div>
		<h1>{heading}{#if entity && badge}{' '}{@render badge(entity)}{/if} <HandMark change={entity?.last_change as { revision: string; cause: string; at: string } | null | undefined} href={tabs.includes('history') ? `${uiBase}/${idPath(id)}/history` : undefined} /></h1>
		{#if entity && subtitle}{@render subtitle(entity)}{/if}
	</div>
	{#if headerDelete && entity && st.kind !== 'edit'}<div class="actions">{@render deleteControls()}</div>{/if}
</header>
{#if headerDelete}<ProblemList problem={deleteProblem} />{/if}
{#if left}
	<div class="problems" role="alert">The change to {left.name} was not saved: {left.problem.title ?? `error ${left.problem.status}`} <button type="button" onclick={() => (left = null)}>Dismiss</button></div>
{/if}
<Tabs label="Sections" items={tabItems} active={`${uiBase}/${idPath(id)}/${tab}`} />
{#if answer && answer.tab === tab && (answer.warnings.length || answer.effects.length)}
	<section class="answer" role="status">
		{#if answer.warnings.length}
			<ul class="warn">
				{#each answer.warnings as w}<li>{w.check} · <Subject id={w.id} text={w.subject} />: {w.message}</li>{/each}
			</ul>
		{/if}
		{#if answer.effects.length}
			<ul class="effects">
				{#each answer.effects as e}<li><Subject id={e.id} text={e.subject} /> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}
			</ul>
		{/if}
	</section>
{/if}
{#if !tabs.includes(tab)}
	<p role="status">This {noun} has no “{tab}” page.</p>
{:else if tab === 'blocks'}
	<StepBanner {st} />
	{#key id}<BlocksTab {base} ui={`${uiBase}/${idPath(id)}/blocks`} batchOnly={!!created && !entity && loadProblem?.status === 404} step={row} write={blockWrite} />{/key}
{:else if tab === 'history'}
	{#key id}<HistoryList entity={id} />{/key}
{:else if tab === 'other'}
	<OtherItems items={entity?.other ?? []} />
{:else if tab === 'options' && entity && scope}
	{#key reloads}
		<StepBanner {st} />
		<OptionsEditor {scope} options={entity.options ?? []} onset={setOption} ondelete={deleteOption} onreload={reload} onqueue={optionOp} step={row} />
	{/key}
{:else if tab === 'statements' && entity && scope}
	{#key reloads}
		<StepBanner {st} />
		<StatementsEditor {scope} statements={entity.statements ?? []} onadd={addStatement} ondelete={deleteStatement} onreload={reload} onqueue={statementOp} step={row} />
	{/key}
{:else if (tab === 'options' || tab === 'statements') && entity && !scope}
	<p role="status">A {noun} takes no {tab}.</p>
{:else if !builtIn.includes(tab) && tabBody}
	{@render tabBody({ tab, entity, reload, refresh: () => void load() })}
{/if}
<ProblemList problem={(st.kind === 'edit' || created) && loadProblem?.status === 404 ? null : loadProblem} />
<!-- A block step says for itself whether what it edits is there. -->
{#if st.kind === 'edit' && loadProblem?.status === 404 && !(editsQueued && own) && rowOf(st.step)?.kind !== 'block'}<BatchOnly />{/if}
{#if (tab === 'options' || tab === 'statements' || tab === 'blocks') && !entity && created && loadProblem?.status === 404 && st.kind !== 'edit'}{@render batchNote(created.n)}{/if}
<!-- The details stay mounted (only hidden) so unsaved edits survive a look at another tab. -->
<div hidden={tab !== 'general'}>
	{#if !row}<StepBanner {st} />{/if}
	{#if editsQueued && !entity && own && loadProblem?.status === 404}
		{@render general({ entity: null, created: created?.body ?? {}, apply, patchOp, step: own, reload, deleteControls })}
	{/if}
	{#if !entity && !own && !row && loadProblem?.status === 404 && created}
		{@render batchNote(created.n)}
		{@render general({ entity: null, created: created.body, apply, patchOp, step: null, reload, deleteControls })}
	{/if}
	{#if entity}
		{#key reloads}
			{#if !row}
				{@render general({ entity, created: null, apply, patchOp, step: own, reload, deleteControls })}
				{#if deleteProblem && !headerDelete}<ProblemList problem={deleteProblem} />{/if}
			{/if}
		{/key}
		{#if entity.parent}
			<section>
				<h2>Parent</h2>
				<p><code>{entity.parent}</code></p>
			</section>
		{/if}
	{/if}
</div>
{#if confirming}
	<Confirm message={`Delete ${noun} ${heading}?`} confirmLabel="Delete" onconfirm={remove} oncancel={() => (confirming = false)} />
{/if}
{/key}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb, .muted { color: var(--muted); }
	.head { display: flex; justify-content: space-between; align-items: flex-start; gap: 1rem; }
	.actions { display: flex; gap: 0.5rem; }
	.danger { color: var(--error); }
</style>
