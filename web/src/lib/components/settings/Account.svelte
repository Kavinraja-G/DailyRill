<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
	import Confirm from '#lib/components/Confirm.svelte';
	import Section from './Section.svelte';
	import { library } from '#lib/library.svelte.ts';
	import { session, signIn } from '#lib/session.svelte.ts';
	import { Task } from '#lib/task.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const task = new Task();
	const me = $derived(session.user!);
	const oidc = $derived(session.status?.oidc);
	const canDisconnect = $derived(me.has_password && session.status?.password_login);
	let disconnecting = $state(false);

	onMount(() => {
		if (page.url.searchParams.get('error') === 'already_linked') toasts.show('Not connected: that login belongs to another account here, or yours has one already.');
	});

	const connect = () => task.run(async () => location.assign(await api.linkOIDC()));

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
			<div class="min-w-0 flex-1 basis-64">
				<h3 class="font-semibold first-letter:uppercase">{oidc.name}</h3>
				<p class="text-ink-soft">
					{#if !me.oidc_linked}
						Connect it to log in without your password.
					{:else if canDisconnect}
						Connected. You can log in with it. If that was not you, disconnect it.
					{:else}
						Connected. It is your only way to log in{session.status?.password_login ? '. To disconnect it, set a password under Security first' : ''}.
					{/if}
				</p>
			</div>
			{#if !me.oidc_linked}<button class="btn" disabled={task.busy} onclick={connect}>Connect {oidc.name}</button>
			{:else if canDisconnect}<button class="btn btn-danger" onclick={() => (disconnecting = true)}>Disconnect {oidc.name}</button>{/if}
		</section>
	{/if}
</Section>
{#if disconnecting && oidc}
	<Confirm
		title="Disconnect {oidc.name}?"
		message="You then log in with your password. Your other devices are logged out."
		action="Disconnect"
		onconfirm={async () => {
			await api.unlinkOIDC();
			signIn(await api.me());
		}}
		onclose={() => (disconnecting = false)}
	/>
{/if}
