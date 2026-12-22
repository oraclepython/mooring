<script lang="ts">
	import { batch, type BatchOp } from '../stores/batch';
	import { stage } from '../stage';
	import type { Problem } from '../api/client';
	import ProblemList from './ProblemList.svelte';
	let {
		op,
		label,
		disabled = false,
		ifMatch,
		about,
		onadded,
		onreload,
		reloadLabel = 'Reload',
		onbusy
	}: {
		op: () => BatchOp;
		label?: string;
		disabled?: boolean;
		/** the draft ETag the data of the op was read at; absent: the current one */
		ifMatch?: string;
		/** what it is about, for a screen reader; not shown, the button stands beside it */
		about?: string;
		/** offered when the draft changed since that read */
		onreload?: () => void;
		reloadLabel?: string;
		/** true while the check runs */
		onbusy?: (busy: boolean) => void;
		onadded?: (warnings: { check: string; message: string }[]) => void;
	} = $props();
	let added = $state(false);
	let busy = $state(false);
	let problem = $state<Problem | null>(null);
	let warnings = $state<{ check: string; message: string }[]>([]);
	let last: string | null = null;

	// One click per form state: an identical op is not queued twice. A new op is queued only after the backend's Stage check accepts it.
	async function click() {
		const o = op();
		// taken now: the form holding this button may be gone when the answer arrives
		const done = onadded;
		// An op with a secret is never "the same": the secret is not compared, so it is not remembered either.
		const secret = (o.body as { secret?: unknown } | undefined)?.secret;
		const j = secret ? null : JSON.stringify(o);
		if (j !== null && j === last) {
			added = true;
			done?.([]);
			return;
		}
		const lock = onbusy;
		busy = true;
		lock?.(true);
		problem = null;
		warnings = [];
		let ans;
		try {
			ans = await stage(o, undefined, ifMatch);
		} finally {
			busy = false;
			lock?.(false);
		}
		if (ans.ok) {
			last = j;
			added = true;
			warnings = ans.warnings;
			done?.(ans.warnings);
		} else {
			problem = ans.problem;
		}
	}
</script>

<button type="button" disabled={disabled || busy} onclick={click}>{busy ? 'Checking…' : added ? `Added (${$batch.length} in batch)` : (label ?? 'Add to batch')}{#if about}<span class="about">: {about}</span>{/if}</button>
{#if problem?.status === 412 && onreload}<button type="button" onclick={onreload}>{reloadLabel}</button>{/if}
{#if warnings.length}
	<ul class="warn">
		{#each warnings as w}
			<li>{w.check}: {w.message}</li>
		{/each}
	</ul>
{/if}
<ProblemList {problem} />

<style>
	.about { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
</style>
