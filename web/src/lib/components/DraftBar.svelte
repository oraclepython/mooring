<script lang="ts">
	import { goto } from '$app/navigation';
	import { draft } from '../stores/draft';
	import { drift } from '../stores/drift';
	const hhmm = (t: string) => new Date(t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
</script>

{#if $drift?.kind === 'drift'}
	<div class="driftband" role="alert">
		<span>dhcpd.conf changed on ns10 at {hhmm($drift.detected_at)}, not by Mooring</span>
		<a href="/drift">Diff</a>
		<a href="/drift">Reconcile</a>
		{#each $drift.draft_overlap ?? [] as o}
			<p class="overlap">Your draft overlaps this hand edit: {o.reason}. Discard the draft or edit dhcpd.conf back. <a href="/draft/diff">Draft</a></p>
		{/each}
	</div>
{:else if $drift?.kind === 'unparseable'}
	<div class="driftband" role="alert">
		<span>dhcpd.conf does not parse: {$drift.parse_error || $drift.summary}</span>
		<a href="/drift">Diff</a>
	</div>
{/if}
<div class="draftbar">
	<span>
		{#if $draft.changes === 0}No changes{:else}Draft: {$draft.changes} {$draft.changes === 1 ? 'change' : 'changes'} · {$draft.warnings} {$draft.warnings === 1 ? 'warning' : 'warnings'}{/if}
	</span>
	<button onclick={() => goto('/draft/diff')}>Diff</button>
	<button disabled={$draft.changes === 0} onclick={() => goto('/draft/test')}>Test</button>
	<button class="deploy" disabled={$draft.changes === 0} onclick={() => goto('/deploy')}>Deploy</button>
</div>

<style>
	.driftband {
		background: var(--error);
		color: var(--on-primary);
		padding: 6px 12px;
		display: flex;
		gap: 12px;
		align-items: center;
		flex-wrap: wrap;
	}
	.driftband .overlap {
		margin: 0;
		flex-basis: 100%;
	}
	.driftband a {
		color: var(--on-primary);
		text-decoration: underline;
	}
</style>
