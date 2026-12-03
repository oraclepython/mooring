<script lang="ts">
	import { goto } from '$app/navigation';
	import { draft } from '../stores/draft';
</script>

<div class="draftbar">
	<span>
		{#if $draft.changes === 0}No changes{:else}Draft: {$draft.changes} {$draft.changes === 1 ? 'change' : 'changes'} · {$draft.warnings} {$draft.warnings === 1 ? 'warning' : 'warnings'}{/if}
	</span>
	<button onclick={() => goto('/draft/diff')}>Diff</button>
	<button disabled={$draft.changes === 0} onclick={() => goto('/draft/test')}>Test</button>
	<button class="deploy" disabled={$draft.changes === 0} onclick={() => goto('/deploy')}>Deploy</button>
</div>
