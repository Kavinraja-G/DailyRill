<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
	import Section from './Section.svelte';
	import { library } from '#lib/library.svelte.ts';
	import { session, signIn } from '#lib/session.svelte.ts';
	import { Task } from '#lib/task.svelte.ts';
	import { PASSWORD_HINT, PASSWORD_MIN } from '#lib/text.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const task = new Task();
	const me = $derived(session.user!);
	const oidc = $derived(session.status?.oidc);
	let current = $state('');
	let password = $state('');

	onMount(() => {
		if (page.url.searchParams.get('error') === 'already_linked') toasts.show('That login already belongs to another account here.');
	});

	const changePassword = () =>
		task.run(async () => {
			await api.changePassword(password, me.has_password ? current : undefined);
			current = password = '';
			signIn(await api.me());
		}, 'Password changed. Your other devices were logged out.');

	const logout = () =>
		task.run(async () => {
			await api.logout();
			library.clear();
			session.user = null;
		});
</script>

<Section title="Account">
	<section class="flex flex-wrap items-center gap-4">
		<p class="mr-auto">Logged in as <strong>{me.username}</strong>{me.is_admin ? ', an admin' : ''}.</p>
		<button class="btn" disabled={task.busy} onclick={logout}>Log out</button>
	</section>
	{#if oidc}
		<section class="flex flex-wrap items-center gap-4">
			<div class="mr-auto">
				<h3 class="font-semibold first-letter:uppercase">{oidc.name}</h3>
				<p class="text-ink-soft">{me.oidc_linked ? 'Connected. You can log in with it.' : 'Connect it to log in without your password.'}</p>
			</div>
			{#if !me.oidc_linked}<a class="btn" href={api.oidcURL(true)} data-sveltekit-reload>Connect {oidc.name}</a>{/if}
		</section>
	{/if}
	{#if session.status?.password_login}
		<section>
			<h3 class="font-semibold">Password</h3>
			<p class="mt-1 text-ink-soft">Changing it logs out your other devices.</p>
			<form
				class="mt-4 max-w-sm space-y-4"
				onsubmit={(e) => {
					e.preventDefault();
					changePassword();
				}}
			>
				<input type="hidden" autocomplete="username" value={me.username} />
				{#if me.has_password}
					<label class="block"><span class="mb-1 block">Current password</span><input class="field" type="password" bind:value={current} required autocomplete="current-password" /></label>
				{/if}
				<label class="block"><span class="mb-1 block">New password</span><input class="field" type="password" bind:value={password} required minlength={PASSWORD_MIN} maxlength="256" autocomplete="new-password" />
					<span class="mt-1 block text-sm text-ink-soft">{PASSWORD_HINT}</span></label>
				<button class="btn btn-main" disabled={task.busy}>{me.has_password ? 'Change password' : 'Set password'}</button>
			</form>
		</section>
	{/if}
</Section>
