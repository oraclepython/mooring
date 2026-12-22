<script lang="ts">
	import Subject from '../../../../lib/components/Subject.svelte';
	import { answered, api, problemOf, type Problem } from '../../../../lib/api/client';
	import type { components } from '../../../../lib/api/schema';
	import OptionsEditor from '../../../../lib/components/OptionsEditor.svelte';
	import type { OptionBody } from '../../../../lib/components/OptionsEditor.svelte';
	import StatementsEditor from '../../../../lib/components/StatementsEditor.svelte';
	import type { StatementBody } from '../../../../lib/components/StatementsEditor.svelte';
	import type { BatchOp } from '../../../../lib/stores/batch';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';
	import { rowStep, stepState } from '../../../../lib/stepedit';
	import { untrack } from 'svelte';
	import { page } from '$app/state';
	import Tabs from '../../../../lib/components/Tabs.svelte';
	import BlocksTab from '../../../../lib/components/BlocksTab.svelte';
	import { entityCall } from '../../../../lib/api/entity';

	type Global = components['schemas']['Global'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Written = Global & components['schemas']['WriteResult'];
	let global = $state<Global | null>(null);
	let etag = $state<string | null>(null);
	let result = $state<{ tab: string; effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let loadProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/global');
		loadProblem = problemOf(response, error);
		if (data) {
			global = data;
			etag = response.headers.get('ETag');
		}
	}
	$effect(() => {
		void load();
	});
	const tab = $derived(page.params.tab ?? 'options');
	const tabItems = $derived(
		(['options', 'statements', 'blocks', 'other'] as const).map((t) => ({
			label: t[0].toUpperCase() + t.slice(1),
			href: `/config/global/${t}`,
			...(t === 'options' ? { count: global?.options?.length ?? 0 } : t === 'statements' ? { count: global?.statements?.length ?? 0 } : {})
		}))
	);

	// take applies a write's answer: the page shows the API's new state and keeps the new ETag.
	function take(data: Written | undefined, response: Response, error: unknown, at: string): Problem | null {
		if (!data) return problemOf(response, error);
		global = data;
		result = { tab: at, effects: data.effects, warnings: data.warnings };
		etag = response.headers.get('ETag') ?? etag;
		return null;
	}
	// An answer waits on the tab its write was made on and is gone once that tab is left.
	let shownTab = untrack(() => tab);
	// counts tab changes: a form that was left is gone, even when its tab is shown again
	let visit = 0;
	let left = $state<Problem | null>(null);
	$effect(() => {
		const was = shownTab;
		shownTab = tab;
		if (was !== tab) visit++;
		if (was !== tab && untrack(() => result?.tab) === was) result = null;
	});
	function reload() {
		result = null;
		reloads++;
		void load();
	}
	const noEtag: Problem = { status: 0, title: 'The page ETag could not be read; reload the page' };

	async function setOption(name: string, body: OptionBody) {
		if (!etag) return noEtag;
		const at = tab;
		const r = await answered(api.PUT('/v1/global/options/{name}', { params: { path: { name }, header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error, at);
	}
	async function deleteOption(name: string) {
		if (!etag) return noEtag;
		const at = tab;
		const r = await answered(api.DELETE('/v1/global/options/{name}', { params: { path: { name }, header: { 'If-Match': etag } } }));
		return take(r.data, r.response, r.error, at);
	}
	async function addStatement(body: StatementBody, replace?: string) {
		if (!etag) return noEtag;
		const at = tab;
		const r = await answered(api.POST('/v1/global/statements', { params: { header: { 'If-Match': etag } }, body: { ...body, ...(replace ? { replace } : {}) } }));
		return take(r.data, r.response, r.error, at);
	}
	async function deleteStatement(body: StatementBody) {
		if (!etag) return noEtag;
		const at = tab;
		const r = await answered(api.DELETE('/v1/global/statements', { params: { header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error, at);
	}

	async function blockWrite(method: 'POST' | 'PATCH' | 'DELETE', path: string, read: string, body?: unknown): Promise<Problem | null> {
		const at = tab;
		const seen = visit;
		const r = await entityCall(method, path, { etag: read, body });
		const p = r.data ? null : (problemOf(r.response, r.error) ?? { status: r.response.status, title: 'The API sent an empty answer; reload and check' });
		if (p) {
			if (at !== tab || seen !== visit) left = p;
			return p;
		}
		// Its ETag alone would be newer than the options shown here, and hide a change made elsewhere: read both.
		void load();
		const w = r.data as { effects?: Effect[]; warnings?: Finding[] };
		result = { tab: at, effects: w.effects ?? [], warnings: w.warnings ?? [] };
		return null;
	}

	const st = $derived(stepState());
	const row = $derived(rowStep(st));
	// The queued ops are exactly what Apply would send alone (ruling 10c-1).
	function optionOp(kind: 'set' | 'delete', name: string, body?: OptionBody): BatchOp {
		const path = `/v1/global/options/${encodeURIComponent(name)}`;
		return kind === 'set' ? { method: 'PUT', path, body: { ...body }, form: `/config/global/options?edit=option:${encodeURIComponent(name)}` } : { method: 'DELETE', path };
	}
	function statementOp(kind: 'add' | 'delete', body: StatementBody, replace?: string): BatchOp {
		return { method: kind === 'add' ? 'POST' : 'DELETE', path: '/v1/global/statements', body: kind === 'add' ? { ...body, ...(replace ? { replace } : {}) } : body, ...(kind === 'add' ? { form: '/config/global/statements?edit=statement' } : {}) };
	}
</script>

<nav class="crumb"><span>Global</span></nav>
<h1>Global</h1>
<StepBanner {st} />
<ProblemList problem={loadProblem} />
<Tabs label="Sections" items={tabItems} active={`/config/global/${tab}`} />
{#if left}
	<div class="problems" role="alert">The change to Global was not saved: {left.title ?? `error ${left.status}`} <button type="button" onclick={() => (left = null)}>Dismiss</button></div>
{/if}
{#if result && result.tab === tab && (result.warnings.length || result.effects.length)}
	<section class="answer" role="status">
		{#if result.warnings.length}
			<ul class="warn">
				{#each result.warnings as w}<li>{w.check} · <Subject id={w.id} text={w.subject} />: {w.message}</li>{/each}
			</ul>
		{/if}
		{#if result.effects.length}
			<ul class="effects">
				{#each result.effects as e}<li><Subject id={e.id} text={e.subject} /> {e.key ?? ''}: {e.old ?? ''} → {e.new ?? ''}</li>{/each}
			</ul>
		{/if}
	</section>
{/if}
{#if tab === 'blocks'}
	<BlocksTab base="/v1/global" ui="/config/global/blocks" step={row} write={blockWrite} />
{:else if global}
	{#if tab === 'options'}
		{#key reloads}
			<OptionsEditor scope="global" options={global.options ?? []} onset={setOption} ondelete={deleteOption} onreload={reload} onqueue={optionOp} step={row} />
		{/key}
	{:else if tab === 'statements'}
		{#key reloads}
			<StatementsEditor scope="global" statements={global.statements ?? []} onadd={addStatement} ondelete={deleteStatement} onreload={reload} onqueue={statementOp} step={row} />
		{/key}
	{:else if tab === 'other'}
		<section class="other">
			<h2>Other</h2>
			<p class="muted">Not edited by Mooring</p>
			<ul class="rows muted">
				{#each global.other ?? [] as o}
					<li><code>{o.kind}</code> <code class="mono">{o.text}</code></li>
				{/each}
			</ul>
		</section>
	{/if}
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.crumb { color: var(--muted); }
	.muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
</style>
