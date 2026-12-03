<script lang="ts">
	import { api, problemOf, type Problem } from '../../lib/api/client';
	import type { components } from '../../lib/api/schema';
	import OptionsEditor from '../../lib/components/OptionsEditor.svelte';
	import StatementsEditor from '../../lib/components/StatementsEditor.svelte';
	import ProblemList from '../../lib/components/ProblemList.svelte';

	type Global = components['schemas']['Global'];
	let global = $state<Global | null>(null);
	let etag = $state<string | null>(null);
	let loadProblem = $state<Problem | null>(null);

	async function load() {
		const { data, response, error } = await api.GET('/v1/global');
		loadProblem = problemOf(response, error);
		if (data) {
			global = data;
			etag = response.headers.get('ETag');
		}
	}
	$effect(() => {
		void load();
	});

	// take applies a write's answer: the page shows the API's new state and keeps the new ETag.
	function take(data: Global | undefined, response: Response, error: unknown): Problem | null {
		if (!data) return problemOf(response, error);
		global = data;
		etag = response.headers.get('ETag') ?? etag;
		return null;
	}
	const ifMatch = () => ({ 'If-Match': etag ?? '' });

	async function setOption(name: string, value: string) {
		const r = await api.PUT('/v1/global/options/{name}', { params: { path: { name }, header: ifMatch() }, body: { value } });
		return take(r.data, r.response, r.error);
	}
	async function deleteOption(name: string) {
		const r = await api.DELETE('/v1/global/options/{name}', { params: { path: { name }, header: ifMatch() } });
		return take(r.data, r.response, r.error);
	}
	async function addStatement(statement: string) {
		const r = await api.POST('/v1/global/statements', { params: { header: ifMatch() }, body: { statement } });
		return take(r.data, r.response, r.error);
	}
	async function deleteStatement(statement: string) {
		const r = await api.DELETE('/v1/global/statements', { params: { header: ifMatch() }, body: { statement } });
		return take(r.data, r.response, r.error);
	}
</script>

<nav class="crumb"><span>Global</span></nav>
<h1>Global</h1>
<ProblemList problem={loadProblem} />
{#if global}
	<OptionsEditor options={global.options ?? []} onset={setOption} ondelete={deleteOption} />
	<StatementsEditor statements={global.statements ?? []} onadd={addStatement} ondelete={deleteStatement} />
	<section class="other">
		<h2>Other</h2>
		<p class="muted">Not edited by Mooring</p>
		<ul class="rows muted">
			{#each global.other ?? [] as o}
				<li><code>{o.kind}</code> <code class="mono">{o.text}</code></li>
			{/each}
		</ul>
	</section>
{/if}

<style>
	.crumb { color: var(--muted); }
	.muted { color: var(--muted); }
	.rows { list-style: none; padding: 0; }
	.mono { font-family: ui-monospace, monospace; }
</style>
