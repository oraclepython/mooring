<script lang="ts">
	import { answered, api, noRead, problemOf, type Problem } from '../api/client';
	import type { components } from '../api/schema';
	import type { Line } from '../confdiff';
	import ConfView from './ConfView.svelte';
	import ReadNotes from './ReadNotes.svelte';
	import ReadRefusal from './ReadRefusal.svelte';

	// after: a finished restore, which makes the tab read again.
	let { id, status, after }: { id: string; status: string; after: unknown } = $props();
	let file = $state<components['schemas']['DeploymentFile'] | null>(null);
	let problem = $state<Problem | null>(null);

	// Only the latest read applies.
	let seq = 0;
	$effect(() => {
		const i = id;
		void after;
		const mine = ++seq;
		file = null;
		problem = null;
		void answered(api.GET('/v1/deployments/{id}/file', { params: { path: { id: i } } }), noRead).then(({ data, response, error }) => {
			if (mine !== seq) return;
			if (data) file = data;
			else problem = problemOf(response, error);
		});
	});

	const lines = $derived.by((): Line[] => {
		if (!file) return [];
		const texts = file.text.split('\n');
		if (texts.at(-1) === '') texts.pop();
		return texts.map((text, i) => ({ op: ' ', new: i + 1, text }));
	});
</script>

<ReadNotes {status} exact={file?.exact} />
{#if problem}
	<ReadRefusal {problem} />
{:else if file}
	<ConfView {lines} diff={false} label="dhcpd.conf of this deployment" />
{/if}
