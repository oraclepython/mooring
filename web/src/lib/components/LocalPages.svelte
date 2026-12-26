<script lang="ts" generics="T">
	// Pages a list that is already whole in the browser; the page is not kept in the address.
	import { untrack, type Snippet } from 'svelte';
	import { mooring } from '../stores/mooring';
	import Pager from './Pager.svelte';

	/** show: index of a row to bring into view; -1 or absent for none */
	let { rows, show = -1, children }: { rows: T[]; show?: number; children: Snippet<[T[]]> } = $props();

	let offset = $state(0);
	let chosen = $state<number | null>(null);
	const limit = $derived(chosen ?? $mooring?.settings.page_size ?? 25);

	$effect.pre(() => {
		const past = offset > 0 && offset >= rows.length;
		if (past) offset = Math.max(0, Math.floor((rows.length - 1) / limit) * limit);
	});
	// Only a change of show moves the page: paging away afterwards stays.
	const wanted = $derived(show);
	$effect.pre(() => {
		const i = wanted;
		if (i >= 0) untrack(() => (offset = Math.floor(i / limit) * limit));
	});
</script>

{@render children(rows.slice(offset, offset + limit))}
{#if rows.length > 0}
	<Pager total={rows.length} {offset} {limit} onpage={(o) => (offset = o)} onsize={(s) => { chosen = s; offset = 0; }} />
{/if}
