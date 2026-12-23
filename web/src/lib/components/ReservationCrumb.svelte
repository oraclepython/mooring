<script lang="ts">
	import { answered, api, noRead } from '../api/client';
	import { idPath } from '../api/paths';
	import { reservationsHref } from '../fromsubnet';
	import { batch } from '../stores/batch';

	/** from: the subnet the user started from; null: the overall list */
	let { from }: { from: string | null } = $props();
	let network = $state('');
	let gone = $state(false);
	// A subnet that is only in the batch is named by its queued network.
	const queued = $derived.by(() => {
		const o = $batch.find((o) => o.method === 'POST' && o.path === '/v1/subnets' && (o.body as { id?: unknown } | undefined)?.id === from);
		const n = (o?.body as { network?: unknown } | undefined)?.network;
		return typeof n === 'string' ? n : '';
	});
	// Only the latest read applies; a slower, older answer is dropped.
	let seq = 0;
	$effect(() => {
		const id = from;
		const mine = ++seq;
		network = '';
		gone = false;
		if (!id) return;
		void answered(api.GET('/v1/subnets/{id}', { params: { path: { id } } }), noRead).then(({ data, response }) => {
			if (mine !== seq) return;
			network = data?.network ?? '';
			gone = response.status === 404;
		});
	});
	// A subnet that no longer exists has no list to go back to.
	const start = $derived(gone && !queued ? null : from);
</script>

{#if start}<a href="/network/subnets">Subnets</a> › <a href={`/network/subnets/${idPath(start)}/general`}>{network || queued || start}</a> › {/if}<a href={reservationsHref(start)}>Reservations</a> › 
