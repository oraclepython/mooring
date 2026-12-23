<script lang="ts">
	import { onMount, tick, type Snippet } from 'svelte';
	import type { Problem } from '../api/client';
	import { KINDS, armAt, armIndex, armPath, emptyBlock, errorsAt, errorsElsewhere, newKey, toCreate, toPatch, type Arm, type BlockKind, type BlockModel, type BranchChoice } from '../blockform';
	import BodyLines from './BodyLines.svelte';
	import ProblemList from './ProblemList.svelte';

	let {
		initial,
		was,
		kinds = false,
		branches,
		branch,
		apply,
		oncancel,
		onreload,
		onkind,
		held = [],
		focus = false,
		extra
	}: {
		initial: BlockModel;
		/** the block as read; absent: a new block */
		was?: BlockModel;
		/** offer the kind (new block only) */
		kinds?: boolean;
		/** where a new nested block goes */
		branches?: BranchChoice[];
		branch?: string;
		apply?: (body: Record<string, unknown>) => Promise<Problem | null>;
		/** absent: the buttons of `extra` bring their own Cancel */
		oncancel?: () => void;
		onreload?: () => void;
		/** the kind the form is on: once at the start, then at every change */
		onkind?: (k: BlockKind) => void;
		/** queued creates inside this block, by the branch each goes into */
		held?: { n: number; branch: string }[];
		/** focus the first field on opening */
		focus?: boolean;
		/** the batch buttons; `lock` disables the form while their check runs */
		extra?: Snippet<[{ body: () => Record<string, unknown>; unchanged: boolean; kind: BlockKind; branch: string; conflict: boolean; busy: boolean; lock: (on: boolean) => void }]>;
	} = $props();

	let m = $state($state.snapshot(initial));
	let chosen = $state(branch ?? branches?.[0]?.value ?? '');
	let problem = $state<Problem | null>(null);
	let busy = $state(false);
	let locked = $state(false);
	let root: HTMLDivElement;
	let plus = $state<HTMLButtonElement>();
	onMount(() => {
		onkind?.(m.kind);
		if (focus) root.querySelector<HTMLElement>('input, select')?.focus();
	});

	// A queued nested block names its branch by position: that position must keep its arm.
	const start = $state.snapshot(initial);
	const conflicts = $derived(held.filter((s) => s.branch !== '' && armAt(m, s.branch) !== armAt(start, s.branch)));

	const place = () => {
		const text = branches?.find((b) => b.value === chosen)?.text;
		return { branch: chosen, ...(text === undefined ? {} : { branch_text: text }) };
	};
	const request = (): Record<string, unknown> => (was ? toPatch(m, was) : { ...toCreate(m), ...(branches ? place() : {}) });
	const unchanged = $derived(!!was && Object.keys(toPatch(m, was)).length === 0);

	const headKey = (a: Arm) => (a.kind === 'elsif' ? 'expr' : 'value');
	const headLabel = (a: Arm) => (a.kind === 'elsif' ? 'condition' : 'value');
	/** the paths a field below shows the errors of */
	const paths = $derived([
		...(m.kind === 'if' || m.kind === 'switch' ? ['expr'] : m.kind === 'on' ? ['events'] : ['name', 'params']),
		...(m.kind === 'switch' ? [] : m.lines.map((_, i) => `body[${i}]`)),
		...m.arms.flatMap((a, i) => {
			const p = armPath(m, i);
			const lines = a.lines.map((_, j) => `${p}.body[${j}]`);
			return a.kind === 'elsif' || a.kind === 'case' ? [`${p}.${headKey(a)}`, ...lines] : lines;
		})
	]);

	// Lines and arms moved since a request make the paths of its answer point elsewhere.
	let changes = 0;
	let outdated = $state(false);
	/** the problem as far as its paths still fit the form */
	const placed = $derived(outdated ? null : problem);
	const restructured = () => {
		changes++;
		problem = null;
	};
	const has = (kind: Arm['kind']) => m.arms.some((a) => a.kind === kind);

	function setKind(kind: BlockKind) {
		const next = emptyBlock(kind);
		const cond = (k: BlockKind) => k === 'if' || k === 'switch';
		if (cond(kind) && cond(m.kind)) next.expr = m.expr;
		if (kind !== 'switch' && m.kind !== 'switch') next.lines = m.lines;
		m = next;
		restructured();
		onkind?.(kind);
	}
	function toggle(event: string, on: boolean) {
		m.events = on ? [...m.events, event] : m.events.filter((e) => e !== event);
	}
	async function addArm(kind: Arm['kind']) {
		const a: Arm = { key: newKey(), kind, head: '', lines: [{ key: newKey(), text: '' }] };
		const other = kind === 'elsif' ? m.arms.findIndex((x) => x.kind === 'else') : -1;
		if (other < 0) m.arms.push(a);
		else m.arms.splice(other, 0, a);
		restructured();
		await tick();
		root.querySelector<HTMLInputElement>(`[data-arm="${a.key}"] input`)?.focus();
	}
	function moveArm(i: number, by: number) {
		[m.arms[i], m.arms[i + by]] = [m.arms[i + by], m.arms[i]];
		restructured();
	}
	async function removeArm(i: number) {
		m.arms.splice(i, 1);
		restructured();
		const next = m.arms[Math.min(i, m.arms.length - 1)];
		await tick();
		if (next) root.querySelector<HTMLElement>(`[data-arm="${next.key}"] .arm-head .danger`)?.focus();
		else plus?.focus();
	}
	async function run() {
		if (busy || !apply) return;
		busy = true;
		const sent = changes;
		try {
			const answer = await apply(request());
			outdated = changes !== sent;
			problem = answer;
		} finally {
			busy = false;
		}
	}
</script>

{#snippet errorsOf(path: string)}
	{#each errorsAt(placed, path) as e}<div class="error field-error" role="alert">{e}</div>{/each}
{/snippet}
{#snippet field(text: string, path: string, value: string, set: (v: string) => void)}
	<div class="field">
		<label>{text} <input class="mono" aria-invalid={errorsAt(placed, path).length ? 'true' : undefined} {value} oninput={(e) => set(e.currentTarget.value)} /></label>
		{@render errorsOf(path)}
	</div>
{/snippet}

<div class="form" bind:this={root}>
<fieldset class="all" disabled={locked}>
	{#if kinds}
		<div class="field">
			<span aria-hidden="true">Kind</span>
			<select aria-label="Block kind" value={m.kind} onchange={(e) => setKind(e.currentTarget.value as BlockKind)}>
				{#each KINDS as k}<option value={k}>{k}</option>{/each}
			</select>
		</div>
	{/if}
	{#if branches}
		<div class="field">
			<span aria-hidden="true">Goes into</span>
			<select aria-label="Branch" bind:value={chosen}>
				{#each branches as b}<option value={b.value}>{b.label}</option>{/each}
			</select>
		</div>
	{/if}

	{#if m.kind === 'if'}
		{@render field('Condition', 'expr', m.expr, (v) => (m.expr = v))}
	{:else if m.kind === 'switch'}
		{@render field('Expression', 'expr', m.expr, (v) => (m.expr = v))}
	{:else if m.kind === 'on'}
		<div class="field">
			{#each ['commit', 'release', 'expiry'] as ev}
				<label class="event">
					<input type="checkbox" checked={m.events.includes(ev)} aria-invalid={errorsAt(placed, 'events').length ? 'true' : undefined} onchange={(e) => toggle(ev, e.currentTarget.checked)} />
					{ev}
				</label>
			{/each}
			{@render errorsOf('events')}
		</div>
	{:else}
		{@render field('Function name', 'name', m.name, (v) => (m.name = v))}
		{@render field('Parameters', 'params', m.params, (v) => (m.params = v))}
	{/if}

	{#if m.kind !== 'switch'}
		<BodyLines bind:lines={m.lines} label="Body" path="body" problem={placed} onstructure={restructured} />
	{/if}

	{#each m.arms as a, i (a.key)}
		{@const single = a.kind === 'else' || a.kind === 'default'}
		{@const label = single ? a.kind : `${a.kind} ${armIndex(m, i) + 1}`}
		{@const path = armPath(m, i)}
		<fieldset data-arm={a.key}>
			<legend>{a.kind}</legend>
			<!-- the arm's own controls stand at its head, so they are not taken for those of its last line -->
			<div class="arm-head">
				{#if !single}
					<span aria-hidden="true">{a.kind === 'elsif' ? 'Condition' : 'Value'}</span>
					<input class="mono" aria-label={`${label} ${headLabel(a)}`} aria-invalid={errorsAt(placed, `${path}.${headKey(a)}`).length ? 'true' : undefined} bind:value={a.head} />
				{/if}
				{#if a.kind !== 'else'}
					<button type="button" aria-label={`Move ${label} up`} disabled={i === 0} onclick={() => moveArm(i, -1)}>Move up</button>
					<button type="button" aria-label={`Move ${label} down`} disabled={i === m.arms.length - 1 || m.arms[i + 1].kind === 'else'} onclick={() => moveArm(i, 1)}>Move down</button>
				{/if}
				<button type="button" class="danger" aria-label={`Remove ${label}`} onclick={() => removeArm(i)}>Remove {a.kind}</button>
			</div>
			{#if !single}{@render errorsOf(`${path}.${headKey(a)}`)}{/if}
			<BodyLines bind:lines={a.lines} {label} path={`${path}.body`} problem={placed} onstructure={restructured} />
		</fieldset>
	{/each}

	{#if m.kind === 'if'}
		<button type="button" bind:this={plus} onclick={() => addArm('elsif')}>+ elsif</button>
		{#if !has('else')}<button type="button" onclick={() => addArm('else')}>+ else</button>{/if}
	{:else if m.kind === 'switch'}
		<button type="button" bind:this={plus} onclick={() => addArm('case')}>+ case</button>
		{#if !has('default')}<button type="button" onclick={() => addArm('default')}>+ default</button>{/if}
	{/if}

	{#if problem?.status === 412}
		<div class="error field-error" role="alert">The draft changed since this block was read</div>
		<button type="button" onclick={() => onreload?.()}>Reload (drops what you typed)</button>
	{:else}
		<ProblemList problem={outdated ? problem : errorsElsewhere(problem, paths)} />
	{/if}

	{#each conflicts as s (s.n)}
		<div class="error field-error" role="alert">Step {s.n + 1} of the batch puts a block into a branch that this change moves or removes; remove that step first and queue it again afterwards</div>
	{/each}

	<div class="buttons foot">
		{#if apply}<button type="button" class="primary" disabled={busy || unchanged || conflicts.length > 0} onclick={run}>Apply to draft</button>{/if}
		{@render extra?.({ body: request, unchanged, kind: m.kind, branch: chosen, conflict: conflicts.length > 0, busy, lock: (on) => (locked = on) })}
		{#if oncancel}<button type="button" onclick={oncancel}>Cancel</button>{/if}
	</div>
</fieldset>
</div>

<style>
	.field, .arm-head { padding: 4px 0; }
	.mono { font-family: ui-monospace, monospace; min-width: 28em; }
	.event { margin-right: 1em; }
	fieldset { border: 1px solid var(--border); border-radius: 6px; margin: 8px 0; }
	fieldset.all { border: 0; margin: 0; padding: 0; min-width: 0; }
	.foot { margin-top: 8px; }
</style>
