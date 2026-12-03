<script lang="ts">
	import { page } from '$app/state';
	import LoginForm from '../../lib/components/LoginForm.svelte';
	import { safeNext } from '../../lib/stores/session';
	const next = $derived(safeNext(page.url.searchParams.get('next')));
</script>

<div class="login">
	<div class="dialog">
		<h1>⚓ Mooring</h1>
		<LoginForm {next} />
	</div>
</div>
