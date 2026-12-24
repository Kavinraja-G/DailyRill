<script lang="ts">
	import '../app.css';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { whenLoggedOut } from '#lib/api.ts';
	import { library } from '#lib/library.svelte.ts';
	import { loadSession, prefs, session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
	let error = $state('');

	whenLoggedOut(() => {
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

<div aria-live="polite" class="pointer-events-none fixed inset-x-0 bottom-6 z-50 flex justify-center px-4">
	{#if toasts.message}<p class="rounded-lg bg-ink px-4 py-2.5 font-semibold text-chalk">{toasts.message}</p>{/if}
</div>
