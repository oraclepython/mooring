<script lang="ts">
	import LoginForm from './LoginForm.svelte';
	import { sessionExpired } from '../stores/session';
	import { refreshDraft } from '../stores/draft';

	function done() {
		sessionExpired.set(false);
		void refreshDraft();
	}
</script>

{#if $sessionExpired}
	<div class="overlay" role="dialog" aria-modal="true" aria-label="Session expired">
		<div class="dialog">
			<h2>Session expired</h2>
			<LoginForm onsuccess={done} />
		</div>
	</div>
{/if}
