<script lang="ts">
	import { api } from '#lib/api.ts';
	import Welcome from '#lib/components/Welcome.svelte';
	import { session, signIn } from '#lib/session.svelte.ts';
	import { PASSWORD_HINT, PASSWORD_MIN } from '#lib/text.ts';

	let username = $state('');
	let password = $state('');
	let error = $state('');
	let busy = $state(false);

	async function setup(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			signIn(await api.setup(username, password));
			session.status = await api.status();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

<Welcome title="Create your account">
	<p class="mb-6">This first account is the admin. You can add other people later.</p>
	<form onsubmit={setup} class="space-y-4">
		<label class="block"><span class="mb-1 block font-semibold">Username</span>
			<input class="field" bind:value={username} required maxlength="64" autocomplete="username" autocapitalize="off" spellcheck="false" /></label>
		<label class="block"><span class="mb-1 block font-semibold">Password</span>
			<input class="field" type="password" bind:value={password} required minlength={PASSWORD_MIN} maxlength="256" autocomplete="new-password" />
			<span class="mt-1 block text-sm text-ink-soft">{PASSWORD_HINT}</span></label>
		{#if error}<p role="alert" class="text-danger">{error}</p>{/if}
		<button class="btn btn-main w-full" disabled={busy}>Create account</button>
	</form>
</Welcome>
