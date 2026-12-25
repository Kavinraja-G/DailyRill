<script lang="ts">
	import '../app.css';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, whenLoggedOut } from '#lib/api.ts';
	import Toaster from '#lib/components/Toaster.svelte';
	import { identity } from '#lib/identity.svelte.ts';
	import { lazy } from '#lib/lazy.ts';
	import { library } from '#lib/library.svelte.ts';
	import { storage } from '#lib/platform.ts';
	import { loadSession, prefs, session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
	let error = $state('');

	let checking = false;
	whenLoggedOut(async () => {
		if (checking || !session.user) return;
		// Every login brings a new cookie, and a request on its way may still have had the old one.
		checking = true;
		const stillIn = await api.me().then(() => true, (e) => e.code !== 'logged_out');
		checking = false;
		if (stillIn) return;
		identity.cancel();
		session.user = null;
		library.clear();
	});

	const start = () => {
		error = '';
		loadSession().catch((e) => (error = e.message));
	};
	start();

	// Where this visitor belongs: setup, then login, then the app.
	const outside = $derived(['/login', '/setup'].includes(page.url.pathname));
	const target = $derived(
		!session.status ? undefined : session.user ? (outside ? '/' : undefined) : session.status.setup_required ? '/setup' : '/login'
	);
	const ready = $derived(session.status && (!target || target === page.url.pathname));
	$effect(() => {
		if (target && target !== page.url.pathname) goto(target, { replace: true });
	});

	// Back from the login provider, after confirming who they are.
	const back = storage.get('back');
	storage.set('back', '');
	if (back && page.url.search === '?settings=security') {
		goto('/' + back, { replace: true });
		toasts.show('Confirmed. You can make your change now.');
	}

	$effect(() => {
		const dark = matchMedia('(prefers-color-scheme: dark)');
		const apply = () => {
			const root = document.documentElement;
			root.dataset.theme = prefs.theme === 'system' ? (dark.matches ? 'dark' : 'light') : prefs.theme;
			// Colors the browser's own bar on phones.
			document
				.querySelector('meta[name=theme-color]')
				?.setAttribute('content', getComputedStyle(root).getPropertyValue('--bank').trim());
		};
		apply();
		dark.addEventListener('change', apply);
		return () => dark.removeEventListener('change', apply);
	});
</script>

{#if error}
	<main class="grid h-full place-items-center p-6 text-center" role="alert">
		<div>
			<p class="text-lg">{error}</p>
			<button class="btn btn-main mt-4" onclick={start}>Try again</button>
		</div>
	</main>
{:else if ready}
	{@render children()}
{/if}

{#if identity.asking && session.user}
	{#await lazy(import('#lib/components/ConfirmIdentity.svelte'), identity.cancel) then part}
		{#if part}<part.default />{/if}
	{/await}
{/if}
{#if !toasts.inDialog}<Toaster />{/if}
