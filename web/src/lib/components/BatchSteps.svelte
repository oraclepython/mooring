<script lang="ts">
	import type { BatchOp } from '../stores/batch';
	import { move, remove } from '../stores/batch';
	type Row = { summary?: string; status?: number; error?: string[] };
	let { ops, rows = [] }: { ops: BatchOp[]; rows?: Row[] } = $props();
	// The step's own page, in step-edit mode: step=<i> joins the form's query.
	const editHref = (form: string, i: number) => `${form}${form.includes('?') ? '&' : '?'}step=${i}`;
</script>

<table class="steps">
	<thead><tr><th>#</th><th>step</th><th>summary</th><th>result</th><th></th></tr></thead>
	<tbody>
		{#each ops as op, i (i)}
			{@const r = rows[i]}
			<tr class:bad={r?.error?.length}>
				<td>{i}</td>
				<td class="mono"><span>{op.method}</span> <span>{op.path}</span></td>
				<td>{r?.summary ?? ''}</td>
				<td>
					{#if r?.status !== undefined}{r.status}{/if}
					{#each r?.error ?? [] as e}<div class="error" role="alert">{e}</div>{/each}
				</td>
				<td>
					<button aria-label={`Move step ${i + 1} up`} disabled={i === 0} onclick={() => move(i, i - 1)}>↑</button>
					<button aria-label={`Move step ${i + 1} down`} disabled={i === ops.length - 1} onclick={() => move(i, i + 1)}>↓</button>
					{#if op.form}<a href={editHref(op.form, i)} aria-label={`Edit step ${i + 1}`}>Edit</a>{/if}
					<button aria-label={`Remove step ${i + 1}`} onclick={() => remove(i)}>✕</button>
				</td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	.steps { width: 100%; border-collapse: collapse; }
	.steps td, .steps th { text-align: left; padding: 4px; border-top: 1px solid var(--border); }
	.mono { font-family: ui-monospace, monospace; }
	.bad { background: var(--error-bg); }
</style>
