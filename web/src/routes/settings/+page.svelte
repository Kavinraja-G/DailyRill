<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { api, type Backups, type User } from '#lib/api.ts';
	import { APP_NAME } from '#lib/app.ts';
	import AccentPicker from '#lib/components/AccentPicker.svelte';
	import Confirm from '#lib/components/Confirm.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { library } from '#lib/library.svelte.ts';
	import { saveFile } from '#lib/platform.ts';
	import { prefs, session, type Theme } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const me = $derived(session.user!);
	let users = $state<User[]>([]);
	let backups = $state<Backups>();
	let current = $state('');
	let password = $state('');
	let newName = $state('');
	let newPassword = $state('');
	let newAdmin = $state(false);
	let deleting = $state<User | null>(null);
	let busy = $state(false);

	const loadUsers = async () => (users = await api.users());
	onMount(() => {
		if (page.url.searchParams.get('error') === 'already_linked') toasts.show('That login already belongs to another account here.');
		if (session.user?.is_admin) {
			loadUsers().catch(toasts.error);
			api.backups().then((b) => (backups = b), toasts.error);
		}
	});

	async function run(work: () => Promise<unknown>, done?: string) {
		busy = true;
		try {
			await work();
			if (done) toasts.show(done);
		} catch (e) {
			toasts.error(e);
		} finally {
			busy = false;
		}
	}

	const themes: [Theme, string][] = [
		['dark', 'Dark'],
		['light', 'Light'],
		['system', 'Match my device']
	];

	const changePassword = () =>
		run(async () => {
			await api.changePassword(password, me.has_password ? current : undefined);
			current = password = '';
			session.user = await api.me();
		}, 'Password changed. Your other devices were logged out.');

	const importFile = (e: Event) => {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		run(async () => {
			const { added, skipped } = await api.importOPML(file);
			input.value = '';
			toasts.show(`Added ${added} feeds` + (skipped ? `, skipped ${skipped} you already follow` : ''));
		});
	};

	const addUser = () =>
		run(async () => {
			const u = await api.createUser(newName, newPassword, newAdmin);
			newName = newPassword = '';
			newAdmin = false;
			await loadUsers();
			toasts.show(`Created ${u.username}`);
		});

	const update = (u: User, body: { is_admin?: boolean; disabled?: boolean }) =>
		run(async () => {
			await api.updateUser(u.id, body);
			await loadUsers();
		});

	const size = (n: number) => (n < 1e6 ? `${Math.ceil(n / 1e3)} KB` : `${(n / 1e6).toFixed(1)} MB`);
</script>

<svelte:head><title>Settings - {APP_NAME}</title></svelte:head>

<main class="h-full overflow-y-auto bg-chalk pt-[env(safe-area-inset-top)]">
	<div class="mx-auto max-w-2xl px-5 pb-24">
		<header class="flex h-20 items-center gap-2">
			<a href="/" class="icon-btn -ml-2" aria-label="Back to your articles"><Icon name="back" /></a>
			<h1 class="text-2xl font-extrabold tracking-tight">Settings</h1>
		</header>

		<section class="block-section">
			<h2>Appearance</h2>
			<fieldset class="flex flex-wrap gap-2">
				<legend class="mb-3 font-semibold">Theme</legend>
				{#each themes as [value, label] (value)}
					<label class="btn has-checked:bg-water has-checked:text-chalk has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-water">
						<input type="radio" name="theme" class="sr-only" checked={prefs.theme === value} onchange={() => prefs.setTheme(value)} />{label}
					</label>
				{/each}
			</fieldset>
			<AccentPicker />
			<p class="text-sm text-ink-soft">Changes apply at once and are saved on this device.</p>
		</section>

		<section class="block-section">
			<h2>Your feeds</h2>
			<p>OPML is the file format feed readers use to move subscriptions between each other.</p>
			<div class="flex flex-wrap gap-2">
				<label class="btn cursor-pointer has-focus-visible:outline-2 has-focus-visible:outline-water">Import OPML<input type="file" accept=".opml,.xml,text/xml" class="sr-only" onchange={importFile} disabled={busy} /></label>
				<button class="btn" disabled={busy} onclick={() => run(async () => saveFile('dailyrill-feeds.opml', await api.exportOPML()))}>Export OPML</button>
			</div>
		</section>

		<section class="block-section">
			<h2>Your account</h2>
			<p>Logged in as <strong>{me.username}</strong>.</p>
			{#if session.status?.oidc}
				{#if me.oidc_linked}
					<p>Connected to {session.status.oidc.name}.</p>
				{:else}
					<a class="btn" href={api.oidcURL(true)} data-sveltekit-reload>Connect {session.status.oidc.name}</a>
				{/if}
			{/if}
			{#if session.status?.password_login}
				<form
					class="max-w-sm space-y-4"
					onsubmit={(e) => {
						e.preventDefault();
						changePassword();
					}}
				>
					<input type="hidden" autocomplete="username" value={me.username} />
					{#if me.has_password}
						<label class="block"><span class="mb-1 block font-semibold">Current password</span><input class="field" type="password" bind:value={current} required autocomplete="current-password" /></label>
					{/if}
					<label class="block"><span class="mb-1 block font-semibold">New password</span><input class="field" type="password" bind:value={password} required minlength="10" maxlength="256" autocomplete="new-password" />
						<span class="mt-1 block text-sm text-ink-soft">At least 10 characters.</span></label>
					<button class="btn" disabled={busy}>{me.has_password ? 'Change password' : 'Set password'}</button>
				</form>
			{/if}
			<button
				class="btn btn-danger"
				onclick={() =>
					run(async () => {
						await api.logout();
						library.clear();
						session.user = null;
					})}>Log out</button
			>
		</section>

		{#if me.is_admin}
			<section class="block-section">
				<h2>People</h2>
				<p>Everyone has their own feeds and articles. Nobody can see anyone else's.</p>
				<ul class="divide-y divide-bank-deep">
					{#each users as u (u.id)}
						<li class="flex flex-wrap items-center gap-2 py-2">
							<span class={['mr-auto', u.disabled && 'text-ink-soft line-through']}><strong>{u.username}</strong>{u.is_admin ? ' (admin)' : ''}</span>
							{#if u.id !== me.id}
								<button class="btn" disabled={busy} onclick={() => update(u, { is_admin: !u.is_admin })}>{u.is_admin ? 'Remove admin' : 'Make admin'}</button>
								<button class="btn" disabled={busy} onclick={() => update(u, { disabled: !u.disabled })}>{u.disabled ? 'Turn on' : 'Turn off'}</button>
								<button class="btn btn-danger" disabled={busy} onclick={() => (deleting = u)}>Delete</button>
							{/if}
						</li>
					{/each}
				</ul>
				<form
					class="max-w-sm space-y-4"
					onsubmit={(e) => {
						e.preventDefault();
						addUser();
					}}
				>
					<h3 class="font-bold">Add someone</h3>
					<label class="block"><span class="mb-1 block font-semibold">Username</span><input class="field" bind:value={newName} required maxlength="64" autocomplete="off" autocapitalize="off" /></label>
					<label class="block"><span class="mb-1 block font-semibold">Password</span><input class="field" type="password" bind:value={newPassword} required minlength="10" maxlength="256" autocomplete="new-password" /></label>
					<label class="flex items-center gap-3"><input type="checkbox" class="size-5 accent-water" bind:checked={newAdmin} />Admin</label>
					<button class="btn" disabled={busy}>Create account</button>
				</form>
			</section>

			<section class="block-section">
				<h2>Backups</h2>
				<p>A checked backup is made every day and the last 7 are kept in the data folder. Copy them to another machine too.</p>
				{#if backups?.last_error}<p role="alert" class="text-danger">The latest backup failed: {backups.last_error}</p>{/if}
				{#if backups?.backups.length}
					<ul class="text-sm">
						{#each backups.backups as b (b.name)}
							<li class="flex justify-between gap-4 py-1"><span class="truncate">{new Date(b.created_at).toLocaleString()}</span><span class="shrink-0 text-ink-soft">{size(b.size)}</span></li>
						{/each}
					</ul>
				{:else}
					<p class="text-ink-soft">No backups yet.</p>
				{/if}
				<button class="btn" disabled={busy} onclick={() => run(async () => (backups = await api.backUp()), 'Backup made and checked')}>Back up now</button>
			</section>
		{/if}

		<p class="mt-12 text-sm text-ink-soft">{APP_NAME} {session.status?.version}</p>
	</div>
</main>

{#if deleting}
	{const u = $derived(deleting)}
	<Confirm
		title="Delete {u.username}?"
		message="Their account, feeds and articles are deleted for good."
		action="Delete account"
		onconfirm={async () => {
			await api.deleteUser(u.id);
			await loadUsers();
		}}
		onclose={() => (deleting = null)}
	/>
{/if}

<style>
	.block-section {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 1rem;
		padding-block: 2rem;
	}
	.block-section > :global(:is(ul, form)) {
		width: 100%;
	}
	h2 {
		font-size: 1.25rem;
		font-weight: 700;
	}
</style>
