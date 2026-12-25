<script lang="ts">
	import { api, type ApiError, type Me } from '#lib/api.ts';
	import { browserHasPasskeys, logInWithPasskey } from '#lib/passkeys.ts';
	import { plural } from '#lib/text.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	let {
		user = '',
		password: withPassword,
		passkey: withPasskey,
		onlogin
	}: {
		/** Set when only this person may log in. */
		user?: string;
		password: boolean;
		passkey: boolean;
		onlogin: (me: Me) => void;
	} = $props();

	let username = $state('');
	let password = $state('');
	let code = $state('');
	let error = $state('');
	let busy = $state(false);
	let step = $state<'password' | 'app' | 'passkey' | 'recovery'>('password');
	let second = $state({ app: false, passkey: false });

	async function run(work: () => Promise<void>) {
		busy = true;
		error = '';
		try {
			await work();
		} catch (e) {
			error = (e as Error).message;
			if ((e as ApiError).code === 'login_expired') step = 'password';
		} finally {
			busy = false;
		}
	}

	const logIn = () =>
		run(async () => {
			const answer = await api.login(user || username, password);
			if (!('second_step' in answer)) return onlogin(answer);
			second = { ...answer.second_step, passkey: answer.second_step.passkey && browserHasPasskeys() };
			show(second.app ? 'app' : second.passkey ? 'passkey' : 'recovery');
		});
	const usePasskey = () => run(async () => onlogin(await logInWithPasskey()));
	const sendCode = () =>
		run(async () => {
			const recovering = step === 'recovery';
			onlogin(await api.secondStep(recovering ? { recovery_code: code } : { code }));
			if (!recovering) return;
			const left = (await api.security()).recovery_codes;
			toasts.show(`You have ${plural(left, 'recovery code')} left. Make new ones under Settings > Security.`);
		});

	function show(next: typeof step) {
		step = next;
		code = error = '';
	}
	const submit = (work: () => void) => (e: SubmitEvent) => {
		e.preventDefault();
		work();
	};
</script>

{#snippet passkeyButton(main: boolean)}
	<button type="button" class={['btn w-full', main && 'btn-main']} disabled={busy} onclick={usePasskey}>
		{step === 'password' ? 'Log in with a passkey' : 'Use your passkey'}
	</button>
{/snippet}

{#if error}<p role="alert" class="mb-5 text-danger">{error}</p>{/if}
{#if step === 'password'}
	{#if withPassword}
		<form onsubmit={submit(logIn)} class="space-y-4">
			{#if user}
				<input type="hidden" autocomplete="username" value={user} />
			{:else}
				<label class="block"><span class="mb-1 block font-semibold">Username</span>
					<input class="field" bind:value={username} required autocomplete="username" autocapitalize="off" spellcheck="false" /></label>
			{/if}
			<label class="block"><span class="mb-1 block font-semibold">Password</span>
				<input class="field" type="password" bind:value={password} required autocomplete="current-password" /></label>
			<button class="btn btn-main w-full" disabled={busy}>Log in</button>
		</form>
	{/if}
	{#if withPasskey && browserHasPasskeys()}
		<div class={withPassword ? 'mt-4' : ''}>{@render passkeyButton(!withPassword)}</div>
	{/if}
{:else}
	{#if step === 'passkey'}
		<p class="mb-4">Your password is right. Now confirm with your passkey.</p>
		{@render passkeyButton(true)}
	{:else}
		<form onsubmit={submit(sendCode)} class="space-y-4">
			{#key step}
				<!-- svelte-ignore a11y_autofocus -->
				<label class="block">
					<span class="mb-1 block font-semibold">{step === 'app' ? 'Code from your authenticator app' : 'Recovery code'}</span>
					{#if step === 'app'}
						<input class="field text-xl tracking-[0.25em] tabular-nums" bind:value={code} required autofocus inputmode="numeric" autocomplete="one-time-code" maxlength="7" />
					{:else}
						<input class="field font-mono" bind:value={code} required autofocus autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="40" />
						<span class="mt-1 block text-sm text-ink-soft">One of those you saved when you turned on two-factor login. Each works once.</span>
					{/if}
				</label>
			{/key}
			<button class="btn btn-main w-full" disabled={busy}>Log in</button>
		</form>
	{/if}
	<ul class="mt-6 space-y-3 text-water underline underline-offset-4">
		{#if second.app && step !== 'app'}<li><button onclick={() => show('app')}>Use a code from your app</button></li>{/if}
		{#if second.passkey && step !== 'passkey'}<li><button onclick={() => show('passkey')}>Use your passkey</button></li>{/if}
		{#if step !== 'recovery'}<li><button onclick={() => show('recovery')}>Use a recovery code</button></li>{/if}
		<li><button onclick={() => show('password')}>Start again</button></li>
	</ul>
{/if}
