<script lang="ts">
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
	import Welcome from '#lib/components/Welcome.svelte';
	import { session, signIn } from '#lib/session.svelte.ts';

	const messages: Record<string, string> = {
		provider_unavailable: 'The login provider cannot be reached right now. Try again in a moment.',
		provider_refused: 'The login provider did not let you in.',
		login_failed: 'That login did not work or took too long. Try again.',
		signup_refused: 'You have no account here yet. Ask the admin to let you in.',
		account_disabled: 'This account is turned off. Ask the admin to turn it back on.'
	};
	const code = page.url.searchParams.get('error');
	let error = $state(code ? (messages[code] ?? messages.login_failed) : '');
	let username = $state('');
	let password = $state('');
	let busy = $state(false);

	async function login(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			signIn(await api.login(username, password));
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

<Welcome title="Log in">
	{#if error}<p role="alert" class="mb-5 text-danger">{error}</p>{/if}
	{#if session.status?.password_login}
		<form onsubmit={login} class="space-y-4">
			<label class="block"><span class="mb-1 block font-semibold">Username</span>
				<input class="field" bind:value={username} required autocomplete="username" autocapitalize="off" spellcheck="false" /></label>
			<label class="block"><span class="mb-1 block font-semibold">Password</span>
				<input class="field" type="password" bind:value={password} required autocomplete="current-password" /></label>
			<button class="btn btn-main w-full" disabled={busy}>Log in</button>
		</form>
	{/if}
	{#if session.status?.oidc}
		<a class="btn mt-4 w-full" href={api.oidcURL()} data-sveltekit-reload>Log in with {session.status.oidc.name}</a>
	{/if}
</Welcome>
