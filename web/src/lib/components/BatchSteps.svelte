<script lang="ts">
	import type { BatchOp } from '../stores/batch';
	import { move, remove } from '../stores/batch';
	import { heldRefs, secretLost } from '../stores/secrets';
	import Subject from './Subject.svelte';
	import { groupSteps, type Entity } from '../batchgroups';
	type Row = { summary?: string; status?: number; error?: string[]; findings?: { id?: string; check: string; subject: string; severity?: string; message: string }[] };
	let { ops, rows = [], entities = [] }: { ops: BatchOp[]; rows?: Row[]; entities?: Entity[] } = $props();
	const groups = $derived(groupSteps(ops, entities));
	// The step's own page, in step-edit mode: step=<i> joins the form's query.
	const editHref = (form: string, i: number) => `${form}${form.includes('?') ? '&' : '?'}step=${i}`;
</script>

<table class="steps">
	<thead><tr><th>#</th><th>step</th><th>summary</th><th>result</th><th></th></tr></thead>
	{#each groups as g (g.key)}
	<tbody>
		<tr class="group"><th colspan="5">{#if g.href}<a href={g.href}>{g.title}</a>{:else}{g.title}{/if}</th></tr>
		{#each g.steps as i (i)}
			{@const op = ops[i]}
			{@const r = rows[i]}
			<tr class:bad={r?.error?.length || r?.findings?.some((f) => f.severity === 'error')}>
				<td>{i + 1}</td>
				<td class="mono"><span>{op.method}</span> <span>{op.path}</span></td>
				<td>
					{r?.summary ?? ''}
					{#if op.secretRef}
						{#if $heldRefs && secretLost(op)}<div class="error" role="alert">secret not kept: edit this step and type it again</div>
						{:else}<small class="muted">with a secret, kept in this tab only</small>{/if}
					{/if}
				</td>
				<td>
					{#if r?.status !== undefined}{r.status}{/if}
					{#each r?.error ?? [] as e}<div class="error" role="alert">{e}</div>{/each}
					{#each r?.findings ?? [] as f}<div class={f.severity === 'error' ? 'error' : 'warn'} role={f.severity === 'error' ? 'alert' : undefined}>{f.check} · <Subject id={f.id} text={f.subject} />: {f.message}</div>{/each}
				</td>
				<td>
					<div class="buttons rowactions">
					<button aria-label={`Move step ${i + 1} up`} disabled={i === 0} onclick={() => move(i, i - 1)}>↑</button>
					<button aria-label={`Move step ${i + 1} down`} disabled={i === ops.length - 1} onclick={() => move(i, i + 1)}>↓</button>
					{#if op.form}<a class="button" href={editHref(op.form, i)} aria-label={`Edit step ${i + 1}`}>Edit</a>{:else}<span class="noedit"></span>{/if}
					<button type="button" class="danger" aria-label={`Remove step ${i + 1}`} onclick={() => remove(i)}>Remove</button>
					</div>
				</td>
			</tr>
		{/each}
	</tbody>
	{/each}
</table>

<style>
	.steps { width: 100%; }
	.noedit { width: 52px; }
	.mono { font-family: ui-monospace, monospace; }
	.group th { text-align: left; background: var(--panel-bg, transparent); }
	.warn { color: var(--warn-text); background: var(--warn-bg); }
	.bad { background: var(--error-bg); }
</style>
