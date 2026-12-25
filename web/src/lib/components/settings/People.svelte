<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type User } from '#lib/api.ts';
	import Confirm from '#lib/components/Confirm.svelte';
	import Menu, { type MenuItem } from '#lib/components/Menu.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Section from './Section.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { Task } from '#lib/task.svelte.ts';
	import { PASSWORD_HINT, PASSWORD_MIN } from '#lib/text.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const task = new Task();
	let users = $state<User[]>([]);
	let deleting = $state<User | null>(null);
	let helping = $state<User | null>(null);
	let disconnecting = $state<User | null>(null);
	const provider = $derived(session.status?.oidc?.name);
	/** The account whose password is being set, or 'new' to create one. */
	let editing = $state<User | 'new' | null>(null);
	let name = $state('');
	let password = $state('');
	let admin = $state(false);
	let error = $state('');

	const load = async () => (users = await api.users());
	onMount(() => void load().catch(toasts.error));

	function open(who: User | 'new') {
		name = password = error = '';
		admin = false;
		editing = who;
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		try {
			if (editing === 'new') {
				await api.createUser(name, password, admin);
				toasts.show(`Created ${name.trim()}`);
			} else if (editing) {
				await api.updateUser(editing.id, { password });
				toasts.show(`Password set. ${editing.username} was logged out everywhere.`);
			}
			editing = null;
			await load();
		} catch (e) {
			error = (e as Error).message;
		}
	}

	const update = (u: User, body: { is_admin?: boolean; disabled?: boolean }) =>
		task.run(async () => {
			await api.updateUser(u.id, body);
			await load();
		});

	const actions = (u: User): MenuItem[] => [
		{ label: 'Set new password', onselect: () => open(u) },
		...(u.two_factor ? [{ label: 'Turn off two-factor login', onselect: () => (helping = u) }] : []),
		...(u.oidc_linked && provider && session.status?.password_login ? [{ label: `Disconnect ${provider}`, onselect: () => (disconnecting = u) }] : []),
		{ label: u.is_admin ? 'Remove admin' : 'Make admin', onselect: () => update(u, { is_admin: !u.is_admin }) },
		{ label: u.disabled ? 'Turn account on' : 'Turn account off', onselect: () => update(u, { disabled: !u.disabled }) },
		{ label: 'Delete account', danger: true, onselect: () => (deleting = u) }
	];
	const role = (u: User) => [u.is_admin && 'Admin', u.two_factor && 'two-factor login', u.oidc_linked && provider, u.disabled && 'Turned off', u.id === session.user?.id && 'you'].filter(Boolean).join(', ');
</script>

<Section title="People">
	<section class="flex flex-wrap items-center gap-x-10 gap-y-4">
		<p class="flex-1 basis-72 text-ink-soft">Everyone has their own feeds and articles, separate from everyone else's.</p>
		<button class="btn btn-main" onclick={() => open('new')}>Add someone</button>
	</section>
	<ul class="divide-y divide-bank-deep">
		{#each users as u (u.id)}
			<li class="flex min-h-14 items-center gap-4">
				<span class={['min-w-0 flex-1 truncate font-semibold', u.disabled && 'text-ink-soft']}>{u.username}</span>
				<span class="text-sm text-ink-soft first-letter:uppercase">{role(u)}</span>
				<span class="size-10">{#if u.id !== session.user?.id}<Menu label="Options for {u.username}" items={actions(u)} />{/if}</span>
			</li>
		{/each}
	</ul>
</Section>

{#if editing}
	{const who = $derived(editing === 'new' ? null : editing)}
	<Modal title={who ? `New password for ${who.username}` : 'Add someone'} onclose={() => (editing = null)}>
		<form class="space-y-4" onsubmit={save}>
			{#if !who}
				<!-- svelte-ignore a11y_autofocus -->
				<label class="block"><span class="mb-1 block font-semibold">Username</span><input class="field" bind:value={name} required maxlength="64" autofocus autocomplete="off" autocapitalize="off" spellcheck="false" /></label>
			{/if}
			<label class="block"><span class="mb-1 block font-semibold">Password</span><input class="field" type="password" bind:value={password} required minlength={PASSWORD_MIN} maxlength="256" autocomplete="new-password" />
				<span class="mt-1 block text-sm text-ink-soft">{PASSWORD_HINT} Pass it on safely; they can change it under Security.</span></label>
			{#if !who}
				<label class="flex items-center gap-3"><input type="checkbox" class="size-5 accent-water" bind:checked={admin} />Admin, who can manage people and backups</label>
			{/if}
			{#if error}<p role="alert" class="text-danger">{error}</p>{/if}
			<button class="btn btn-main w-full">{who ? 'Set password' : 'Create account'}</button>
		</form>
	</Modal>
{/if}
{#if helping}
	{const u = $derived(helping)}
	<Confirm
		title="Turn off two-factor login for {u.username}?"
		message="Do this only if you are sure that {u.username} asked for it, for example after losing their phone. Their password alone opens the account again. They are logged out everywhere."
		action="Turn off"
		onconfirm={async () => {
			await api.updateUser(u.id, { two_factor: false });
			await load();
		}}
		onclose={() => (helping = null)}
	/>
{/if}
{#if disconnecting}
	{const u = $derived(disconnecting)}
	<Confirm
		title="Disconnect {provider} for {u.username}?"
		message="They then log in with their password, and are logged out everywhere. They can connect it again themselves."
		action="Disconnect"
		onconfirm={async () => {
			await api.updateUser(u.id, { oidc_linked: false });
			await load();
		}}
		onclose={() => (disconnecting = null)}
	/>
{/if}
{#if deleting}
	{const u = $derived(deleting)}
	<Confirm
		title="Delete {u.username}?"
		message="Their account, feeds and articles are deleted for good."
		action="Delete account"
		onconfirm={async () => {
			await api.deleteUser(u.id);
			await load();
		}}
		onclose={() => (deleting = null)}
	/>
{/if}
