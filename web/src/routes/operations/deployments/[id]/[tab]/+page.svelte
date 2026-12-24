<script lang="ts">
	import { page } from '$app/state';
	import DeploymentPage from '../../../../../lib/components/DeploymentPage.svelte';

	const id = $derived(page.params.id ?? '');
	const tab = $derived(page.params.tab ?? 'details');
</script>

<!-- Another deployment starts fresh; another tab of the same one keeps a running restore and its result. -->
{#key id}
	<DeploymentPage {id} {tab} />
{/key}
