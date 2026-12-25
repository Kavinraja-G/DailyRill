<script lang="ts">
	import type { Feed, Folder } from '#lib/api.ts';
	import { api } from '#lib/api.ts';
	import { APP_NAME } from '#lib/app.ts';
	import { library } from '#lib/library.svelte.ts';
	import { prefs } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { FolderNode } from '#lib/tree.ts';
	import FeedIcon from './FeedIcon.svelte';
	import Icon from './Icon.svelte';
	import Logo from './Logo.svelte';
	import Menu from './Menu.svelte';
	import type { Editing } from './EditItem.svelte';

	let {
		feedID,
		folderID,
		view,
		settingsHref,
		onadd,
		onedit,
		onremove,
		onnavigate
	}: {
		feedID?: number;
		folderID?: number;
		view: 'all' | 'starred' | 'search' | 'other';
		settingsHref: string;
		onadd: () => void;
		onedit: (item: Editing) => void;
		onremove: (item: { feed: Feed } | { folder: Folder }) => void;
		onnavigate: () => void;
	} = $props();

	const refresh = (feed: Feed) =>
		api.refresh(feed.id).then(() => toasts.show(`Refreshing ${feed.title}`), toasts.error);
</script>

{#snippet count(n: number)}
	{#if n > 0}<span class="text-sm text-ink-soft tabular-nums" aria-label="{n} unread">{n > 9999 ? '9999+' : n}</span>{/if}
{/snippet}

{#snippet row(href: string, label: string, n: number, current: boolean, depth: number, feed?: Feed)}
	<a
		{href}
		onclick={onnavigate}
		aria-current={current ? 'page' : undefined}
		style:padding-left="{0.75 + depth * 1}rem"
		class={['flex min-h-10 min-w-0 flex-1 items-center gap-2.5 rounded-lg pr-2', current ? 'bg-water-pale font-semibold [&_span]:text-inherit' : 'hover:bg-bank-deep']}
	>
		{#if feed}<FeedIcon {feed} />{/if}
		<span class="flex-1 truncate">{label}</span>
		{#if feed?.last_error}<span class="text-danger" title={feed.last_error}><Icon name="warn" size={16} /><span class="sr-only">{feed.last_error}</span></span>{/if}
		{@render count(n)}
	</a>
{/snippet}

{#snippet feedRow(feed: Feed, depth: number)}
	<li class="group flex items-center">
		{@render row(`/?feed=${feed.id}`, feed.title, feed.unread, feedID === feed.id, depth, feed)}
		<div class="reveal">
			<Menu
				label="Options for {feed.title}"
				items={[
					{ label: 'Edit', onselect: () => onedit({ feed }) },
					{ label: 'Refresh now', onselect: () => refresh(feed) },
					{ label: 'Unfollow', danger: true, onselect: () => onremove({ feed }) }
				]}
			/>
		</div>
	</li>
{/snippet}

{#snippet folderRow(node: FolderNode, depth: number)}
	{const open = $derived(prefs.isOpen(node.folder.id))}
	<li>
		<div class="group flex items-center">
			<button
				class="icon-btn -mr-2 w-7!"
				style:margin-left="{depth}rem"
				aria-expanded={open}
				aria-label="{open ? 'Close' : 'Open'} {node.folder.name}"
				onclick={() => prefs.toggleFolder(node.folder.id)}
			>
				<span class={['transition-transform', open && 'rotate-90']}><Icon name="chevron" size={16} /></span>
			</button>
			{@render row(`/?folder=${node.folder.id}`, node.folder.name, node.unread, folderID === node.folder.id, 0)}
			<div class="reveal">
				<Menu
					label="Options for {node.folder.name}"
					items={[
						{ label: 'Edit', onselect: () => onedit({ folder: node.folder }) },
						{ label: 'Delete folder', danger: true, onselect: () => onremove({ folder: node.folder }) }
					]}
				/>
			</div>
		</div>
		{#if open}
			<ul>
				{#each node.folders as child (child.folder.id)}{@render folderRow(child, depth + 1)}{/each}
				{#each node.feeds as feed (feed.id)}{@render feedRow(feed, depth + 1.25)}{/each}
			</ul>
		{/if}
	</li>
{/snippet}

<div class="flex h-full flex-col bg-bank pt-[env(safe-area-inset-top)]">
	<div class="flex h-16 shrink-0 items-center justify-between pr-2 pl-5">
		<a href="/" onclick={onnavigate} class="flex items-center gap-2 text-xl font-extrabold tracking-tight"><Logo />{APP_NAME}</a>
		<button class="icon-btn" aria-label="Follow a site" title="Follow a site" onclick={onadd}><Icon name="plus" /></button>
	</div>
	<nav aria-label="Feeds" class="min-h-0 flex-1 overflow-y-auto px-2 pb-4 text-[0.9375rem]">
		<ul class="top mb-5">
			<li class="flex">{@render row('/', 'All articles', library.tree.unread, view === 'all', 0)}</li>
			<li class="flex">{@render row('/?starred=1', 'Starred', 0, view === 'starred', 0)}</li>
		</ul>
		<ul>
			{#each library.tree.folders as node (node.folder.id)}{@render folderRow(node, 0)}{/each}
			{#each library.tree.feeds as feed (feed.id)}{@render feedRow(feed, 0)}{/each}
		</ul>
		{#if library.feeds.length}
			<button class="mt-3 flex min-h-10 items-center gap-2 rounded-lg px-3 text-ink-soft hover:text-ink" onclick={() => onedit({ newFolder: true })}>
				<Icon name="plus" size={16} />New folder
			</button>
		{/if}
	</nav>
	<a href={settingsHref} data-sveltekit-reset="false" onclick={onnavigate} class="flex min-h-12 shrink-0 items-center gap-3 px-5 pb-[env(safe-area-inset-bottom)] text-ink-soft hover:text-ink">
		<Icon name="settings" />Settings
	</a>
</div>

<style>
	/* Lines the counts up with those of feeds, which have a menu beside them. */
	.top :global(a) {
		padding-right: 3rem;
	}
	/* Menus appear on hover where there is a mouse, and always on touch screens. */
	@media (hover: hover) {
		.reveal {
			opacity: 0;
		}
		.group:hover .reveal,
		.reveal:focus-within,
		.reveal:has(:global([aria-expanded='true'])) {
			opacity: 1;
		}
	}
</style>
