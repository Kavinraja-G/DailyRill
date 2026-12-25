<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
	import Section from './Section.svelte';
	import { library } from '#lib/library.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { Task } from '#lib/task.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const task = new Task();
	const me = $derived(session.user!);
	const oidc = $derived(session.status?.oidc);

	onMount(() => {
		if (page.url.searchParams.get('error') === 'already_linked') toasts.show('That login already belongs to another account here.');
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
			<div class="mr-auto">
				<h3 class="font-semibold first-letter:uppercase">{oidc.name}</h3>
				<p class="text-ink-soft">{me.oidc_linked ? 'Connected. You can log in with it.' : 'Connect it to log in without your password.'}</p>
			</div>
			{#if !me.oidc_linked}<button class="btn" disabled={task.busy} onclick={connect}>Connect {oidc.name}</button>{/if}
		</section>
	{/if}
</Section>
