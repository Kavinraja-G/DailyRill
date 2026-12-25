<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type Me } from '#lib/api.ts';
	import { identity } from '#lib/identity.svelte.ts';
	import { storage } from '#lib/platform.ts';
	import { session, signIn } from '#lib/session.svelte.ts';
	import LoginForm from './LoginForm.svelte';
	import Modal from './Modal.svelte';

	const me = $derived(session.user!);
	const status = $derived(session.status!);
	let passkeys = $state(false);
	let error = $state('');

	onMount(() => {
		api.security().then(
			(s) => (passkeys = s.passkeys_available && s.passkeys.length > 0),
			(e) => (error = e.message)
		);
	});

	function done(who: Me) {
		// A passkey can belong to another account. Then nothing on screen is theirs.
		if (who.id !== me.id) return location.assign('/');
		signIn(who);
		identity.confirmed();
	}
</script>

<Modal title="Confirm it's you" onclose={identity.cancel}>
	<p class="mb-5 text-ink-soft">Log in once more before you change how accounts are protected. It counts for 10 minutes.</p>
	{#if error}<p role="alert" class="mb-5 text-danger">{error}</p>{/if}
	{#if me.has_password || passkeys}
		<LoginForm user={me.username} password={status.password_login && me.has_password} passkey={passkeys} onlogin={done} />
	{/if}
	{#if status.oidc && me.oidc_linked}
		<!-- The way back leads to where they were. -->
		<a class="btn mt-4 w-full" href={api.oidcURL(true)} data-sveltekit-reload onclick={() => storage.set('back', location.search)}>
			Confirm with {status.oidc.name}
		</a>
	{/if}
</Modal>
