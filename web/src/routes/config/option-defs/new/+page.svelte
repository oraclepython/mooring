<script lang="ts">
	import { api } from '../../../../lib/api/client';
	import NewEntity from '../../../../lib/components/NewEntity.svelte';
	import DefForm from '../../../../lib/components/DefForm.svelte';

	let spaces = $state<string[]>([]);
	$effect(() => {
		void (async () => {
			const { data } = await api.GET('/v1/option-spaces');
			spaces = (data?.option_spaces ?? []).map((s) => s.name ?? '').filter(Boolean);
		})();
	});
</script>

<NewEntity collection="option-definitions" kind="option-def" uiBase="/config/option-defs" noun="option definition">
	{#snippet crumb()}<a href="/config/option-defs">Option definitions</a>{/snippet}
	{#snippet form(ctx)}
		<DefForm initial={null} step={ctx.step} {spaces} applyLabel="Create in draft" onapply={ctx.create} onqueue={ctx.op} onadded={ctx.added} disabled={ctx.disabled} />
	{/snippet}
</NewEntity>
