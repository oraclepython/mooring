<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { mooring } from '../../../lib/stores/mooring';
	import { fmtTime } from '../../../lib/time';
	import { api, problemOf } from '../../../lib/api/client';
	import EnginePanel from '../../../lib/components/EnginePanel.svelte';
	import ListPage from '../../../lib/components/ListPage.svelte';
	import { readQuery, writeQuery } from '../../../lib/listquery';
	import { KIND_OPTIONS, LIST_FILTERS, STATUS_OPTIONS, STATUS_WORDS } from '../../../lib/operationwords';
	import { onOpen, onOperationEvent } from '../../../lib/stores/drift';
	import type { components } from '../../../lib/api/schema';

	// an operation that started or moved, here or elsewhere
	let changes = $state(0);
	onMount(() => {
		const offs = [onOperationEvent(() => changes++), onOpen(() => changes++)];
		return () => offs.forEach((off) => off());
	});

	const fields = [
		{ name: 'kind', label: 'Kind', kind: 'select' as const, options: KIND_OPTIONS },
		{ name: 'status', label: 'Status', kind: 'select' as const, options: STATUS_OPTIONS }
	];
	// the list as shown, for the way back from an operation
	const from = $derived.by(() => {
		const size = $mooring?.settings.page_size ?? 25;
		const q = readQuery(page.url, LIST_FILTERS, size);
		return writeQuery(q.filters, q.offset, q.limit, size).slice(1);
	});
	const rowHref = (r: Record<string, unknown>) => `/operations/activity/${encodeURIComponent(String(r.id))}` + (from ? `?from=${encodeURIComponent(from)}` : '');
	const columns = [
		{ key: 'created', label: 'Started' },
		{ key: 'title', label: 'What' },
		{ key: 'status', label: 'Status' },
		{ key: 'finished', label: 'Ended' }
	];
	async function load(q: { filters: Record<string, string>; offset: number; limit: number }) {
		void changes; // read before the await, so ListPage reads again when it changes
		const { data, response, error } = await api.GET('/v1/operations', { params: { query: { ...q.filters, limit: q.limit, offset: q.offset } } });
		return {
			problem: problemOf(response, error),
			total: data?.page.total ?? 0,
			rows: (data?.operations ?? []).map((o) => ({ id: o.id, created: o.created, title: o.title, status: o.status, finished: o.finished ?? '' }))
		};
	}
	const format = (k: string, v: unknown) => {
		if (k === 'created' || k === 'finished') return v ? fmtTime(String(v), $mooring) : '';
		return k === 'status' ? STATUS_WORDS[v as components['schemas']['OperationItem']['status']] : String(v);
	};
</script>

{#snippet intro()}<EnginePanel {changes} />{/snippet}

<ListPage title="Activity" noun="operations" {intro} {fields} {columns} {load} {rowHref} {format} />
