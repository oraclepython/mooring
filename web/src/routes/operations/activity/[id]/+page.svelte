<script lang="ts">
	import { page } from '$app/state';
	import OperationPage from '../../../../lib/components/OperationPage.svelte';

	const id = $derived(page.params.id ?? '');
</script>

<!-- Another operation starts fresh. -->
{#key id}
	<OperationPage {id} />
{/key}
