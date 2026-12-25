<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type Security } from '#lib/api.ts';
	import Confirm from '#lib/components/Confirm.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import { deviceName } from '#lib/device.ts';
	import { addPasskey, browserHasPasskeys } from '#lib/passkeys.ts';
	import { saveFile } from '#lib/platform.ts';
	import { session, signIn } from '#lib/session.svelte.ts';
	import { Task } from '#lib/task.svelte.ts';
	import { PASSWORD_HINT, PASSWORD_MIN, plural } from '#lib/text.ts';
	import { shortTime } from '#lib/time.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import Section from './Section.svelte';

	const task = new Task();
	const me = $derived(session.user!);
	const status = $derived(session.status!);
	let security = $state<Security>();
	let dialog = $state<'password' | 'app' | 'passkey' | 'codes' | null>(null);
	let question = $state<{ title: string; message: string; action: string; run: () => Promise<void> } | null>(null);
	let app = $state({ secret: '', url: '', qr: '' });
	let codes = $state<string[]>([]);
	let text = $state(''); // what is typed in the open dialog
	let error = $state('');

	const ways = $derived(security ? Number(security.app) + security.passkeys.length : 0);

	async function load() {
		security = await api.security();
		signIn(await api.me());
	}
	onMount(() => void load().catch(toasts.error));

	function open(which: typeof dialog, start = '') {
		text = start;
		error = '';
		dialog = which;
	}

	/** Runs what a dialog is for, and shows errors in it. */
	const save = (work: () => Promise<string[] | void>, done: string) => async (e: SubmitEvent) => {
		e.preventDefault();
		error = '';
		task.busy = true;
		try {
			codes = (await work()) ?? [];
			open(codes.length ? 'codes' : null);
			toasts.show(done);
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			task.busy = false;
		}
	};
	const setPassword = save(() => api.changePassword(text), 'Password changed. Your other devices were logged out.');
	const turnOnApp = save(() => api.confirmApp(text), 'Your authenticator app is set up.');
	const makePasskey = save(() => addPasskey(text), 'Passkey added.');

	const setUpApp = () =>
		task.run(async () => {
			app = await api.startApp();
			open('app');
		});

	const lastOne = 'Your password alone will open your account again. Your recovery codes stop working and your other devices are logged out.';
	const removeApp = () =>
		(question = {
			title: 'Turn off the authenticator app?',
			message: ways === 1 ? lastOne : 'You can still use your passkeys and recovery codes.',
			action: 'Turn off',
			run: api.removeApp
		});
	const removePasskey = (p: Security['passkeys'][number]) =>
		(question = {
			title: `Remove ${p.name}?`,
			message: (ways === 1 ? lastOne : 'It no longer opens your account.') + ' You can also delete it on the device.',
			action: 'Remove passkey',
			run: () => api.removePasskey(p.id)
		});
	const newCodes = () =>
		(question = {
			title: 'Make new recovery codes?',
			message: 'The ones you saved before stop working.',
			action: 'Make new codes',
			run: async () => {
				codes = await api.newRecoveryCodes();
				open('codes');
			}
		});

	const logOut = (device?: number) =>
		task.run(async () => {
			await (device ? api.endSession(device) : api.endOtherSessions());
			await load();
		}, 'Logged out');

	const copy = () =>
		navigator.clipboard.writeText(codes.join('\n')).then(
			() => toasts.show('Copied'),
			() => toasts.show('Your browser does not allow copying here. Save them as a file.')
		);
	const download = () =>
		saveFile('dailyrill-recovery-codes.txt', new Blob([`DailyRill recovery codes for ${me.username}\nEach works once.\n\n${codes.join('\n')}\n`], { type: 'text/plain' }));
</script>

{#snippet warnFirst()}
	{#if !me.two_factor}
		<p class="rounded-lg bg-bank p-3 text-sm">After this, your password alone no longer opens your account. Your other devices are logged out.</p>
	{/if}
{/snippet}

<Section title="Security">
	{#if security}
		{#if status.password_login}
			<section class="flex flex-wrap items-center gap-4">
				<div class="mr-auto">
					<h3 class="font-semibold">Password</h3>
					<p class="text-ink-soft">{me.has_password ? 'Changing it logs out your other devices.' : 'You have none yet.'}</p>
				</div>
				<button class="btn" onclick={() => open('password')}>{me.has_password ? 'Change password' : 'Set a password'}</button>
			</section>
			<section>
				<h3 class="font-semibold">Two-factor login is {me.two_factor ? 'on' : 'off'}</h3>
				<p class="mt-1 text-ink-soft">
					{me.two_factor
						? 'Your password also needs a code or a passkey.'
						: 'Your password alone opens your account. Add an app or a passkey, and a stolen password is no longer enough.'}
				</p>
				<ul class="mt-4 divide-y divide-bank-deep border-y border-bank-deep">
					<li class="flex flex-wrap items-center gap-x-4 gap-y-3 py-4">
						<div class="min-w-0 flex-1 basis-64">
							<h4 class="font-semibold">Authenticator app</h4>
							<p class="text-sm text-ink-soft">
								{#if security.app}
									In use. It shows a new code every 30 seconds.
								{:else if security.app_available}
									An app on your phone shows a new code every 30 seconds, for example Aegis, 2FAS or your password manager.
								{:else}
									Not possible on this server yet: whoever runs it has to set DAILYRILL_SECRET_KEY.
								{/if}
							</p>
						</div>
						{#if security.app_available}<button class="btn" disabled={task.busy} onclick={setUpApp}>{security.app ? 'Change phone' : 'Set up app'}</button>{/if}
						{#if security.app}<button class="btn btn-danger" onclick={removeApp}>Turn off</button>{/if}
					</li>
					<li class="py-4">
						<div class="flex flex-wrap items-center gap-x-4 gap-y-3">
							<div class="min-w-0 flex-1 basis-64">
								<h4 class="font-semibold">Passkeys</h4>
								<p class="text-sm text-ink-soft">
									{#if !security.passkeys_available}
										Not possible on this server yet: whoever runs it has to use HTTPS and set DAILYRILL_BASE_URL.
									{:else if !browserHasPasskeys()}
										This browser cannot use passkeys here.
									{:else}
										Log in with your fingerprint, face, PIN or a security key. Fake websites cannot use them.
									{/if}
								</p>
							</div>
							{#if security.passkeys_available && browserHasPasskeys()}
								<button class="btn" onclick={() => open('passkey', deviceName(navigator.userAgent))}>Add a passkey</button>
							{/if}
						</div>
						{#if security.passkeys.length}
							<ul class="mt-3 space-y-1">
								{#each security.passkeys as p (p.id)}
									<li class="flex min-h-10 items-center gap-4">
										<span class="min-w-0 flex-1 truncate">{p.name}</span>
										<span class="text-sm text-ink-soft">{p.last_used_at ? `Used ${shortTime(p.last_used_at)}` : 'Not used yet'}</span>
										<button class="btn btn-danger" aria-label="Remove {p.name}" onclick={() => removePasskey(p)}>Remove</button>
									</li>
								{/each}
							</ul>
						{/if}
					</li>
					{#if me.two_factor}
						<li class="flex flex-wrap items-center gap-x-4 gap-y-3 py-4">
							<div class="min-w-0 flex-1 basis-64">
								<h4 class="font-semibold">Recovery codes</h4>
								<p class={['text-sm', security.recovery_codes > 2 ? 'text-ink-soft' : 'text-danger']}>
									{plural(security.recovery_codes, 'code')} left. Each gets you in once if you lose your phone.
								</p>
							</div>
							<button class="btn" onclick={newCodes}>Make new codes</button>
						</li>
					{/if}
				</ul>
			</section>
		{:else if status.oidc}
			<p class="text-ink-soft">You log in with {status.oidc.name}, which also takes care of two-factor login.</p>
		{/if}
		<section>
			<div class="flex flex-wrap items-center gap-4">
				<h3 class="mr-auto font-semibold">Where you are logged in</h3>
				{#if security.sessions.length > 1}<button class="btn" disabled={task.busy} onclick={() => logOut()}>Log out all others</button>{/if}
			</div>
			<ul class="mt-3 divide-y divide-bank-deep">
				{#each security.sessions as s (s.id)}
					<li class="flex min-h-14 items-center gap-4 py-2">
						<div class="min-w-0 flex-1">
							<p class="truncate" title={s.browser}>{deviceName(s.browser)}</p>
							<p class="truncate text-sm text-ink-soft">{s.address}</p>
						</div>
						{#if s.current}
							<span class="text-sm text-ink-soft">This device</span>
						{:else}
							<span class="text-sm text-ink-soft">{shortTime(s.last_seen_at)}</span>
							<button class="btn" disabled={task.busy} aria-label="Log out {deviceName(s.browser)}" onclick={() => logOut(s.id)}>Log out</button>
						{/if}
					</li>
				{/each}
			</ul>
		</section>
	{/if}
</Section>

{#if dialog === 'password'}
	<Modal title={me.has_password ? 'Change password' : 'Set a password'} onclose={() => open(null)}>
		<form class="space-y-4" onsubmit={setPassword}>
			<input type="hidden" autocomplete="username" value={me.username} />
			<!-- svelte-ignore a11y_autofocus -->
			<label class="block"><span class="mb-1 block font-semibold">New password</span>
				<input class="field" type="password" bind:value={text} required minlength={PASSWORD_MIN} maxlength="256" autofocus autocomplete="new-password" />
				<span class="mt-1 block text-sm text-ink-soft">{PASSWORD_HINT}</span></label>
			{#if error}<p role="alert" class="text-danger">{error}</p>{/if}
			<button class="btn btn-main w-full" disabled={task.busy}>Save password</button>
		</form>
	</Modal>
{:else if dialog === 'app'}
	<Modal title="Set up your app" onclose={() => open(null)}>
		<form class="space-y-4" onsubmit={turnOnApp}>
			<p>Scan this with your authenticator app.</p>
			<img class="mx-auto size-52 rounded-lg" src={app.qr} alt="QR code for your authenticator app" />
			<details class="text-sm">
				<summary class="text-ink-soft">Can't scan it?</summary>
				<p class="mt-2">On this phone, <a class="text-water underline underline-offset-4" href={app.url}>open it in your app</a>. Or type this key into the app:</p>
				<p class="mt-1 font-mono break-words select-all">{app.secret.match(/.{1,4}/g)?.join(' ')}</p>
			</details>
			{#if security?.app}<p class="text-sm">The app you use now stops working for this account.</p>{/if}
			{@render warnFirst()}
			<label class="block"><span class="mb-1 block font-semibold">Code that the app shows</span>
				<input class="field text-xl tracking-[0.25em] tabular-nums" bind:value={text} required inputmode="numeric" autocomplete="one-time-code" maxlength="7" /></label>
			{#if error}<p role="alert" class="text-danger">{error}</p>{/if}
			<button class="btn btn-main w-full" disabled={task.busy}>Turn on</button>
		</form>
	</Modal>
{:else if dialog === 'passkey'}
	<Modal title="Add a passkey" onclose={() => open(null)}>
		<form class="space-y-4" onsubmit={makePasskey}>
			<p>Your browser asks for your fingerprint, face or PIN next, or for your security key.</p>
			<label class="block"><span class="mb-1 block font-semibold">Name</span>
				<input class="field" bind:value={text} required maxlength="60" autocomplete="off" />
				<span class="mt-1 block text-sm text-ink-soft">So that you recognise it in the list.</span></label>
			{@render warnFirst()}
			{#if error}<p role="alert" class="text-danger">{error}</p>{/if}
			<button class="btn btn-main w-full" disabled={task.busy}>Continue</button>
		</form>
	</Modal>
{:else if dialog === 'codes'}
	<Modal title="Save your recovery codes" sticky onclose={() => open(null)}>
		<p>If you lose your phone, each of these gets you in once. Keep them where you find them without it. <strong>They are shown only now.</strong></p>
		<ul class="mt-4 grid grid-cols-1 gap-x-6 gap-y-1.5 rounded-lg bg-bank p-4 font-mono text-[0.9375rem] min-[26rem]:grid-cols-2" aria-label="Recovery codes">
			{#each codes as c (c)}<li>{c}</li>{/each}
		</ul>
		<div class="mt-6 flex flex-wrap justify-end gap-2">
			<button class="btn" onclick={copy}>Copy</button>
			<button class="btn" onclick={download}>Save as file</button>
			<button class="btn btn-main" onclick={() => open(null)}>I have saved them</button>
		</div>
	</Modal>
{/if}
{#if question}
	{const q = $derived(question)}
	<Confirm
		title={q.title}
		message={q.message}
		action={q.action}
		onconfirm={async () => {
			await q.run();
			await load();
		}}
		onclose={() => (question = null)}
	/>
{/if}
