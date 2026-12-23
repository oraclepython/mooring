<script lang="ts">
	import { untrack } from 'svelte';
	import Subject from '../../../../lib/components/Subject.svelte';
	import { answered, api, noRead, problemOf, type Problem } from '../../../../lib/api/client';
	import type { components } from '../../../../lib/api/schema';
	import OptionsEditor from '../../../../lib/components/OptionsEditor.svelte';
	import type { OptionBody } from '../../../../lib/components/OptionsEditor.svelte';
	import StatementsEditor from '../../../../lib/components/StatementsEditor.svelte';
	import type { StatementBody } from '../../../../lib/components/StatementsEditor.svelte';
	import type { BatchOp } from '../../../../lib/stores/batch';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import StepBanner from '../../../../lib/components/StepBanner.svelte';
	import ImpactNote from '../../../../lib/components/ImpactNote.svelte';
	import HandMark from '../../../../lib/components/HandMark.svelte';
	import { rowStep, stepState } from '../../../../lib/stepedit';
	import { parameters, options as loadOptions, optionFull, type CatalogueParameter, type CatalogueOption } from '../../../../lib/stores/catalogue';
	import { page } from '$app/state';
	import { mooring } from '../../../../lib/stores/mooring';
	import Tabs from '../../../../lib/components/Tabs.svelte';
	import BlocksTab from '../../../../lib/components/BlocksTab.svelte';
	import { entityCall } from '../../../../lib/api/entity';
	import { GLOBAL_SECTIONS } from '../../../../lib/globaltabs';

	type Global = components['schemas']['Global'];
	type Effect = components['schemas']['Effect'];
	type Finding = components['schemas']['Finding'];
	type Note = components['schemas']['ImpactNote'];
	type Statement = components['schemas']['Statement'];
	type Option = components['schemas']['Option'];
	type Written = Global & components['schemas']['WriteResult'];
	let global = $state<Global | null>(null);
	let etag = $state<string | null>(null);
	let result = $state<{ tab: string; effects: Effect[]; warnings: Finding[] } | null>(null);
	let reloads = $state(0);
	let loadProblem = $state<Problem | null>(null);
	let notes = $state<Note[]>([]);
	let paramCat = $state<CatalogueParameter[]>([]);
	let optCat = $state<CatalogueOption[]>([]);

	let loadSeq = 0;
	let impactSeq = 0;
	let notesProblem = $state<Problem | null>(null);
	let skipped = $state(0);

	const notesOn = $derived($mooring?.settings.impact_notes !== false);
	async function loadImpact() {
		const mine = ++impactSeq;
		if (!notesOn) {
			notes = [];
			notesProblem = null;
			skipped = 0;
			return;
		}
		const { data, response, error } = await answered(api.GET('/v1/impact', { params: { query: {} } }), noRead);
		if (mine !== impactSeq) return;
		notesProblem = problemOf(response, error);
		notes = data?.notes ?? []; // old notes may describe values that are gone
		skipped = data?.skipped ?? 0;
	}
	async function load() {
		const mine = ++loadSeq;
		const { data, response, error } = await answered(api.GET('/v1/global'), noRead);
		if (mine !== loadSeq) return;
		loadProblem = problemOf(response, error);
		if (data) {
			global = data;
			etag = response.headers.get('ETag');
		}
		void loadImpact();
	}
	$effect(() => {
		void load();
	});
	// load() fetches the notes on open; this follows later flips of the setting.
	let notesWere: boolean | undefined;
	$effect(() => {
		const on = notesOn;
		if (notesWere === undefined || on === notesWere) {
			notesWere = on;
			return;
		}
		notesWere = on;
		void loadImpact(); // off: clears the notes and their messages
	});
	let catState = $state<'loading' | 'ok' | 'error'>('loading');
	// once the catalogue has answered (or failed) the editors stay mounted on a retry
	let everLoaded = $state(false);
	async function loadCatalogue() {
		const wasError = untrack(() => catState) === 'error';
		catState = 'loading';
		try {
			const [p, o] = await Promise.all([parameters('global'), loadOptions('global')]);
			paramCat = p;
			optCat = o;
			// the editors were mounted with the failed (everything-Other) split: mount them anew
			if (wasError) reloads++;
			catState = 'ok';
		} catch {
			catState = 'error';
		}
		everLoaded = true;
	}
	$effect(() => {
		void loadCatalogue();
	});

	const section = $derived(page.params.tab ?? 'server');

	const stmtName = (s: Statement) => s.name ?? s.keyword ?? '';
	const optName = (o: Option) => (o.space && o.space !== 'dhcp' ? `${o.space}.${o.name}` : o.name);
	const stmtSection = (s: Statement) => paramCat.find((c) => c.name === stmtName(s))?.section ?? 'other';
	const optSection = (o: Option) => optCat.find((c) => optionFull(c) === optName(o))?.section ?? 'other';
	const placedStatements = $derived((global?.statements ?? []).filter((s) => stmtSection(s) === section));
	const placedOptions = $derived((global?.options ?? []).filter((o) => optSection(o) === section));
	const tabItems = $derived([
		...GLOBAL_SECTIONS.map((t) => ({
			label: t.label,
			href: `/config/global/${t.key}`,
			count:
				catState === 'loading'
					? undefined
					: (global?.options ?? []).filter((o) => optSection(o) === t.key).length +
						(global?.statements ?? []).filter((s) => stmtSection(s) === t.key).length +
						(t.key === 'other' ? (global?.other ?? []).length : 0)
		})),
		{ label: 'Blocks', href: '/config/global/blocks' }
	]);

	/** the note of an item set here: options carry option notes, statements parameter or permit notes;
	 * occurrence is the number of earlier items of the same name, matching the API's occurrence. */
	function noteFor(kind: 'option' | 'statement', name: string, occurrence: number): string | undefined {
		return notes.find(
			(n) => n.origin === 'here' && n.name === name && n.occurrence === occurrence && (kind === 'option' ? n.kind === 'option' : n.kind === 'parameter' || n.kind === 'permit')
		)?.note;
	}
	const stmtNote = (s: Statement) => {
		const all = global?.statements ?? [];
		const at = all.indexOf(s);
		return noteFor('statement', stmtName(s), all.slice(0, Math.max(at, 0)).filter((x) => stmtName(x) === stmtName(s)).length);
	};
	const optNote = (o: Option) => {
		const all = global?.options ?? [];
		const at = all.indexOf(o);
		return noteFor('option', optName(o), all.slice(0, Math.max(at, 0)).filter((x) => optName(x) === optName(o)).length);
	};
	const firstWord = (text: string | undefined) => (text ?? '').trim().split(/\s+/)[0];
	const isVerbatim = (o: { kind?: string }) => o.kind === 'Verbatim';
	const verbatimNote = (o: { kind?: string; text?: string }) => {
		const all = (global?.other ?? []).filter(isVerbatim);
		const at = all.indexOf(o);
		const word = firstWord(o.text);
		const occurrence = all.slice(0, Math.max(at, 0)).filter((x) => firstWord(x.text) === word).length;
		return notes.find((n) => n.kind === 'verbatim' && n.name === word && n.occurrence === occurrence)?.note;
	};

	// take applies a write's answer: the page shows the API's new state and keeps the new ETag.
	function take(data: Written | undefined, response: Response, error: unknown, at: string): Problem | null {
		if (!data) return problemOf(response, error);
		loadSeq++;
		global = data;
		result = { tab: at, effects: data.effects, warnings: data.warnings };
		etag = response.headers.get('ETag') ?? etag;
		// the answer's items carry no last_change: re-read the page's state so the hand marks come back
		void load();
		return null;
	}
	// An answer waits on the tab its write was made on and is gone once that tab is left.
	let shownTab = untrack(() => section);
	// counts tab changes: a form that was left is gone, even when its tab is shown again
	let visit = 0;
	let left = $state<Problem | null>(null);
	$effect(() => {
		const was = shownTab;
		shownTab = section;
		if (was !== section) visit++;
		if (was !== section && untrack(() => result?.tab) === was) result = null;
	});
	function reload() {
		result = null;
		reloads++;
		void load();
	}
	const noEtag: Problem = { status: 0, title: 'The page ETag could not be read; reload the page' };

	async function setOption(name: string, body: OptionBody) {
		if (!etag) return noEtag;
		const at = section;
		const r = await answered(api.PUT('/v1/global/options/{name}', { params: { path: { name }, header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error, at);
	}
	async function deleteOption(name: string) {
		if (!etag) return noEtag;
		const at = section;
		const r = await answered(api.DELETE('/v1/global/options/{name}', { params: { path: { name }, header: { 'If-Match': etag } } }));
		return take(r.data, r.response, r.error, at);
	}
	async function addStatement(body: StatementBody, replace?: string) {
		if (!etag) return noEtag;
		const at = section;
		const r = await answered(api.POST('/v1/global/statements', { params: { header: { 'If-Match': etag } }, body: { ...body, ...(replace ? { replace } : {}) } }));
		return take(r.data, r.response, r.error, at);
	}
	async function deleteStatement(body: StatementBody) {
		if (!etag) return noEtag;
		const at = section;
		const r = await answered(api.DELETE('/v1/global/statements', { params: { header: { 'If-Match': etag } }, body }));
		return take(r.data, r.response, r.error, at);
	}

	async function blockWrite(method: 'POST' | 'PATCH' | 'DELETE', path: string, read: string, body?: unknown): Promise<Problem | null> {
		const at = section;
		const seen = visit;
		const r = await entityCall(method, path, { etag: read, body });
		const p = r.data ? null : (problemOf(r.response, r.error) ?? { status: r.response.status, title: 'The API sent an empty answer; reload and check' });
		if (p) {
			if (at !== section || seen !== visit) left = p;
			return p;
		}
		// Its ETag alone would be newer than the settings shown here, and hide a change made elsewhere: read both.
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
		return kind === 'set' ? { method: 'PUT', path, body: { ...body }, form: `/config/global/${section}?edit=option:${encodeURIComponent(name)}` } : { method: 'DELETE', path };
	}
	function statementOp(kind: 'add' | 'delete', body: StatementBody, replace?: string): BatchOp {
		return { method: kind === 'add' ? 'POST' : 'DELETE', path: '/v1/global/statements', body: kind === 'add' ? { ...body, ...(replace ? { replace } : {}) } : body, ...(kind === 'add' ? { form: `/config/global/${section}?edit=statement` } : {}) };
	}
</script>

{#snippet stmtAfter(s: Statement)}
	<HandMark change={s.last_change} />
	<ImpactNote note={stmtNote(s)} />
{/snippet}
{#snippet optAfter(o: Option)}
	<HandMark change={o.last_change} />
	<ImpactNote note={optNote(o)} />
{/snippet}

<h1>Global settings</h1>
<p class="muted">Changes go into the draft; deploy to apply them.</p>
<StepBanner {st} />
<ProblemList problem={loadProblem} />
<Tabs label="Sections" items={tabItems} active={`/config/global/${section}`} />
{#if left}
	<div class="problems" role="alert">The change to Global was not saved: {left.title ?? `error ${left.status}`} <button type="button" onclick={() => (left = null)}>Dismiss</button></div>
{/if}
{#if notesProblem}
	<p role="alert" class="muted">The effect notes could not be read: {notesProblem.title ?? `error ${notesProblem.status}`} <button type="button" onclick={() => void loadImpact()}>Try again</button></p>
{:else if skipped}
	<p role="status" class="muted">{skipped === 1 ? '1 pool or reservation could not be evaluated; the notes leave it out.' : `${skipped} pools or reservations could not be evaluated; the notes leave them out.`}</p>
{/if}
{#if catState === 'error'}
	<p role="alert">The settings catalogue could not be read, so every item is listed under Other global settings. <button type="button" onclick={() => void loadCatalogue()}>Try again</button></p>
{/if}
{#if result && result.tab === section && (result.warnings.length || result.effects.length)}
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
{#if section === 'blocks'}
	<BlocksTab base="/v1/global" ui="/config/global/blocks" step={row} write={blockWrite} />
{:else if global && catState === 'loading' && !everLoaded}
	<p class="muted">Loading the settings catalogue…</p>
{:else if global}
	{#key reloads}
		<StatementsEditor scope="global" {section} statements={placedStatements} heading="Settings" after={stmtAfter} onadd={addStatement} ondelete={deleteStatement} onreload={reload} onqueue={statementOp} step={row} />
		<OptionsEditor scope="global" {section} options={placedOptions} heading="Options" after={optAfter} onset={setOption} ondelete={deleteOption} onreload={reload} onqueue={optionOp} step={row} />
	{/key}
	{#if section === 'other'}
		<section class="other">
			<h2>Other</h2>
			<p class="muted">Not edited by Mooring</p>
			<ul class="rows muted">
				{#each global.other ?? [] as o}
					<li><code>{o.kind}</code> <code class="mono">{o.text}</code><ImpactNote note={verbatimNote(o)} /></li>
				{/each}
			</ul>
		</section>
	{/if}
{/if}

<style>
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
</style>
