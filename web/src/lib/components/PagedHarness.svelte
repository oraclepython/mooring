<script lang="ts">
	// A test stand for pagedList: its rows as text, the filter bar and the "N new" line.
	import { untrack } from 'svelte';
	import { pagedList } from '../paged.svelte';
	import FilterBar from './FilterBar.svelte';
	import NewRows from './NewRows.svelte';
	import ProblemList from './ProblemList.svelte';

	type Row = { id: string; at: number };
	let { options, onready }: { options: Parameters<typeof pagedList<Row>>[0]; onready: (list: ReturnType<typeof pagedList<Row>>) => void } = $props();
	const list = pagedList<Row>(untrack(() => options));
	untrack(() => onready(list));
</script>

<ProblemList problem={list.problem} />
<FilterBar fields={[{ name: 'q', label: 'Search', kind: 'text' }]} applied={list.query.filters} onapply={(v) => list.go(v, 0, list.query.limit)} />
<NewRows count={list.fresh} onshow={() => list.page(0)} />
