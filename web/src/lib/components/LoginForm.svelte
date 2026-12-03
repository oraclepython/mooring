<script lang="ts">
	import { goto } from '$app/navigation';
	import { api } from '../api/client';
	import { safeNext } from '../stores/session';

	let { next = '/', onsuccess }: { next?: string; onsuccess?: () => void } = $props();
	let token = $state('');
	let error = $state('');

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		const body = { token };
		let response: Response;
		try {
			({ response } = await api.POST('/v1/session', { body }));
		} catch {
			token = '';
			error = 'No answer from the API';
			return;
		}
		token = ''; // D7: the token is never kept
		if (response.status === 204) {
			if (onsuccess) onsuccess();
			else await goto(safeNext(next));
		} else if (response.status === 401) error = 'Token not accepted';
		else error = `Login failed (${response.status})`;
	}
</script>

<form onsubmit={submit}>
	<label>API token <input type="password" autocomplete="off" bind:value={token} /></label>
	<button class="primary" type="submit">Log in</button>
	{#if error}<p class="error" role="alert">{error}</p>{/if}
</form>
