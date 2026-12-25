<script lang="ts" module>
	import type { Component } from 'svelte';
	import type { IconName } from '../Icon.svelte';
	import Account from './Account.svelte';
	import Appearance from './Appearance.svelte';
	import Backups from './Backups.svelte';
	import Feeds from './Feeds.svelte';
	import ImportExport from './ImportExport.svelte';
	import People from './People.svelte';
	import Security from './Security.svelte';
	import Shortcuts from './Shortcuts.svelte';

	const all: { id: string; label: string; icon: IconName; view: Component; admin?: boolean }[] = [
		{ id: 'appearance', label: 'Appearance', icon: 'look', view: Appearance },
		{ id: 'feeds', label: 'Feeds', icon: 'feeds', view: Feeds },
		{ id: 'import-export', label: 'Import & export', icon: 'transfer', view: ImportExport },
		{ id: 'account', label: 'Account', icon: 'person', view: Account },
		{ id: 'security', label: 'Security', icon: 'security', view: Security },
		{ id: 'people', label: 'People', icon: 'people', view: People, admin: true },
		{ id: 'backups', label: 'Backups', icon: 'backup', view: Backups, admin: true },
		{ id: 'shortcuts', label: 'Keyboard shortcuts', icon: 'keys', view: Shortcuts }
	];
</script>

<script lang="ts">
	import { onMount } from 'svelte';
	import { APP_NAME } from '#lib/app.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import Icon from '../Icon.svelte';
	import Toaster from '../Toaster.svelte';

	let { section, href, onclose }: { section: string; href: (section: string) => string; onclose: () => void } = $props();
	let dialog: HTMLDialogElement;
	let content: HTMLElement;

	const sections = $derived(all.filter((s) => !s.admin || session.user?.is_admin));
	const chosen = $derived(sections.find((s) => s.id === section));
	// Phones start with the menu. Wider windows show the first section beside it.
	const current = $derived(chosen ?? sections[0]);

	onMount(() => {
		dialog.showModal();
		dialog.focus(); // or the first link would be highlighted
		// Nothing outside an open dialog can cover it, so messages move inside.
		toasts.inDialog = true;
		return () => (toasts.inDialog = false);
	});
	$effect(() => {
		void current;
		content.scrollTop = 0;
	});
</script>

<dialog
	bind:this={dialog}
	tabindex="-1"
	{onclose}
	onclick={(e) => e.target === dialog && dialog.close()}
	aria-labelledby="settings-title"
	class="h-dvh max-h-none outline-none w-screen max-w-none overflow-hidden bg-chalk text-ink backdrop:bg-black/40 md:h-[min(44rem,calc(100dvh-3rem))] md:w-[min(60rem,calc(100vw-3rem))] md:rounded-xl md:border md:border-bed"
>
	<div class="flex h-full pt-[env(safe-area-inset-top)] md:pt-0">
		<nav aria-label="Settings" class={['w-full shrink-0 flex-col bg-bank md:flex md:w-60', chosen ? 'hidden' : 'flex']}>
			<div class="flex h-16 shrink-0 items-center justify-between pr-3 pl-5">
				<h1 id="settings-title" class="text-xl font-extrabold tracking-tight">Settings</h1>
				<button class="icon-btn md:hidden" aria-label="Close settings" onclick={() => dialog.close()}><Icon name="close" /></button>
			</div>
			<ul class="flex-1 overflow-y-auto px-2 py-1">
				{#each sections as s (s.id)}
					<li>
						<!-- Moving between sections replaces the address, so Back leaves settings. -->
						<a
							href={href(s.id)}
							data-sveltekit-reset="false"
							data-sveltekit-replacestate
							aria-current={current === s ? 'page' : undefined}
							class={['flex min-h-12 items-center gap-3 rounded-lg px-3 md:min-h-10 md:text-[0.9375rem]', current === s ? 'hover:bg-bank-deep md:bg-water-pale md:font-semibold' : 'hover:bg-bank-deep']}
						>
							<span class="text-ink-soft"><Icon name={s.icon} /></span>{s.label}
							<span class="ml-auto text-ink-soft md:hidden"><Icon name="chevron" size={16} /></span>
						</a>
					</li>
				{/each}
			</ul>
			<p class="px-5 py-4 text-sm text-ink-soft">{APP_NAME} {session.status?.version}</p>
		</nav>
		<div class={['min-w-0 flex-1 flex-col md:flex', chosen ? 'flex' : 'hidden']}>
			<div class="flex h-16 shrink-0 items-center gap-1 px-3 md:hidden">
				<a href={href('')} data-sveltekit-reset="false" data-sveltekit-replacestate class="icon-btn" aria-label="Back to settings"><Icon name="back" /></a>
				<h2 class="flex-1 text-xl font-extrabold tracking-tight">{current.label}</h2>
				<button class="icon-btn" aria-label="Close settings" onclick={() => dialog.close()}><Icon name="close" /></button>
			</div>
			<button class="icon-btn absolute top-3 right-3 z-10 hidden md:grid" aria-label="Close settings" title="Close (Esc)" onclick={() => dialog.close()}><Icon name="close" /></button>
			<div bind:this={content} class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pt-2 pb-12 md:px-10 md:pt-6">
				<div class="max-w-2xl"><current.view /></div>
			</div>
		</div>
	</div>
	<Toaster />
</dialog>
