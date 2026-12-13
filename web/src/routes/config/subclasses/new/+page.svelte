<script lang="ts">
	import { page } from '$app/state';
	import { api } from '../../../../lib/api/client';
	import { idPath } from '../../../../lib/api/paths';
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import SubclassForm from '../../../../lib/components/SubclassForm.svelte';
	import ProblemList from '../../../../lib/components/ProblemList.svelte';
	import { bodyOf, entityStep, stepState } from '../../../../lib/stepedit';

	// The class comes in the URL as its id (?class=class=...); a queued create being edited carries it in its body.
	const own = entityStep(stepState());
	const queuedClass = own ? bodyOf(own).class : undefined;
	const classId = $derived(page.url.searchParams.get('class') || (typeof queuedClass === 'string' ? queuedClass : ''));
	const valid = $derived(/^class=[0-9a-f-]{36}$/.test(classId));
	let className = $state('');
	$effect(() => {
		const cid = classId;
		className = '';
		if (!valid) return;
		void (async () => {
			const r = await api.GET('/v1/classes/{id}', { params: { path: { id: cid } } });
			if (r.data?.name) className = r.data.name;
		})();
	});
</script>

{#if valid}
	<NewEntity collection="subclasses" kind="subclass" uiBase="/config/subclasses" noun="subclass">
		{#snippet crumb()}<a href="/config/classes">Classes</a> › <a href={`/config/classes/${idPath(classId)}/general`}>{className || classId}</a> ›{/snippet}
		{#snippet form(ctx)}
			<SubclassForm initial={null} {classId} {className} step={ctx.step} applyLabel="Create in draft" onapply={(b) => ctx.create({ ...b, class: classId })} onqueue={(b) => ctx.op({ ...b, class: classId })} onadded={ctx.added} disabled={ctx.disabled} />
		{/snippet}
	</NewEntity>
{:else}
	<nav class="crumb"><a href="/config/classes">Classes</a> › <span>New</span></nav>
	<h1>New subclass</h1>
	<ProblemList problem={{ status: 0, title: 'Open a class and use New subclass' }} />
{/if}
