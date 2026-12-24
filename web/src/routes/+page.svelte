<script lang="ts">
	import { onMount, tick, untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, type Feed, type Folder } from '#lib/api.ts';
	import { APP_NAME } from '#lib/app.ts';
	import AddFeed from '#lib/components/AddFeed.svelte';
	import ArticleList from '#lib/components/ArticleList.svelte';
	import Confirm from '#lib/components/Confirm.svelte';
	import EditItem, { type Editing } from '#lib/components/EditItem.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Reader from '#lib/components/Reader.svelte';
	import Shortcuts from '#lib/components/Shortcuts.svelte';
	import Sidebar from '#lib/components/Sidebar.svelte';
	import { library } from '#lib/library.svelte.ts';
	import { openLink } from '#lib/platform.ts';
	import { prefs } from '#lib/session.svelte.ts';
	import { stream } from '#lib/stream.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// The address holds what is shown, so back, bookmarks and reload all work.
	const params = $derived(page.url.searchParams);
	const num = (name: string) => Number(params.get(name)) || undefined;
	const feedID = $derived(num('feed'));
	const folderID = $derived(num('folder'));
	const openID = $derived(num('article'));
	const starred = $derived(params.has('starred'));
	const query = $derived(params.get('q') ?? '');
	const scope = $derived(feedID || folderID ? 'other' : starred ? 'starred' : query ? 'search' : 'all');
	const unreadOnly = $derived(prefs.unreadOnly && !starred && !query);
	const feed = $derived(feedID ? library.feed(feedID) : undefined);
	const title = $derived(
		query
			? `Results for “${query}”`
			: starred
				? 'Starred'
				: feedID
					? (feed?.title ?? 'Feed')
					: folderID
						? (library.folder(folderID)?.name ?? 'Folder')
						: 'All articles'
	);

	let dialog = $state<'add' | 'keys' | null>(null);
	let editing = $state<Editing | null>(null);
	let removing = $state<{ feed: Feed } | { folder: Folder } | null>(null);
	let drawer = $state(false);
	let searching = $state(false);
	let search = $state('');
	let list = $state<ArticleList>();

	const filter = $derived(
		JSON.stringify({
			feed_id: feedID,
			folder_id: folderID,
			starred: starred || undefined,
			q: query || undefined,
			unread: unreadOnly || undefined
		})
	);
	$effect(() => {
		const f = JSON.parse(filter);
		untrack(() => {
			stream.open(f);
			list?.toTop();
			search = query;
			searching = !!query;
		});
	});

	onMount(() => {
		library.load().catch(toasts.error);
		let timer = 0;
		const stop = api.onFeedUpdated((e) => {
			stream.waiting += feedID && feedID !== e.feed_id ? 0 : e.new_articles;
			// Many feeds finish close together; reload the counts once.
			clearTimeout(timer);
			timer = window.setTimeout(() => {
				library.load().catch(() => {});
				if (!stream.articles.length && stream.waiting) stream.reload();
			}, 400);
		});
		return () => {
			stop();
			clearTimeout(timer);
		};
	});

	function link(article?: number) {
		const p = new URLSearchParams(params.toString());
		if (article) p.set('article', String(article));
		else p.delete('article');
		return p.size ? '/?' + p : '/';
	}
	const close = () => goto(link(), { replace: true, reset: false });

	async function step(by: number) {
		const i = stream.articles.findIndex((a) => a.id === openID);
		const next = stream.articles[i < 0 ? 0 : i + by];
		if (!next) return;
		await goto(link(next.id), { replace: !!openID, reset: false });
		await tick();
		list?.reveal(next.id);
	}

	async function refresh() {
		try {
			await api.refresh(feedID);
			toasts.show(feed ? `Checking ${feed.title}` : 'Checking all feeds');
		} catch (e) {
			toasts.error(e);
		}
	}

	async function showNew() {
		await stream.reload();
		list?.toTop();
	}

	async function openSearch() {
		searching = true;
		await tick();
		document.getElementById('search')?.focus();
	}

	const runSearch = () => goto(search.trim() ? '/?q=' + encodeURIComponent(search.trim()) : '/');

	async function remove() {
		if (!removing) return;
		if ('feed' in removing) {
			await api.unfollow(removing.feed.id);
			if (feedID === removing.feed.id) await goto('/');
			else stream.reload();
		} else {
			await api.deleteFolder(removing.folder.id);
			if (folderID === removing.folder.id) await goto('/');
		}
		await library.load();
	}

	function onkeydown(e: KeyboardEvent) {
		const el = e.target as HTMLElement;
		if (e.ctrlKey || e.metaKey || e.altKey || document.querySelector('dialog[open], [role=menu]')) return;
		if (el.closest('input, textarea, select')) {
			if (e.key === 'Escape') el.blur();
			return;
		}
		const open = stream.articles.find((a) => a.id === openID);
		const actions: Record<string, () => unknown> = {
			j: () => step(1),
			k: () => step(-1),
			o: () => open?.url && openLink(open.url),
			s: () => open && stream.setStarred(open, !open.starred),
			m: () => open && stream.setRead(open, !open.read),
			A: () => !starred && !query && stream.markAllRead(),
			u: () => prefs.setUnreadOnly(!prefs.unreadOnly),
			v: () => prefs.setView(prefs.view === 'list' ? 'grid' : 'list'),
			r: refresh,
			n: () => (dialog = 'add'),
			'/': openSearch,
			'?': () => (dialog = 'keys'),
			Escape: () => (drawer ? (drawer = false) : openID && close())
		};
		const action = actions[e.key];
		if (action) {
			e.preventDefault();
			action();
		}
	}

	async function importFile(e: Event) {
		const file = (e.currentTarget as HTMLInputElement).files?.[0];
		if (!file) return;
		try {
			const { added } = await api.importOPML(file);
			toasts.show(`Added ${added} feeds. Articles arrive as each one loads.`);
			await library.load();
		} catch (e) {
			toasts.error(e);
		}
	}
</script>

<svelte:window {onkeydown} />
<svelte:head><title>{library.tree.unread ? `(${library.tree.unread}) ` : ''}{title} - {APP_NAME}</title></svelte:head>

{#snippet sidebar()}
	<Sidebar
		{feedID}
		{folderID}
		view={scope}
		onadd={() => ((drawer = false), (dialog = 'add'))}
		onedit={(item) => ((drawer = false), (editing = item))}
		onremove={(item) => ((drawer = false), (removing = item))}
		onnavigate={() => (drawer = false)}
	/>
{/snippet}

<div class="flex h-full">
	<div class="hidden w-72 shrink-0 xl:block">{@render sidebar()}</div>
	{#if drawer}
		<div class="fixed inset-0 z-40 flex xl:hidden">
			<div class="w-[min(20rem,85vw)]">{@render sidebar()}</div>
			<button class="flex-1 bg-[rgb(10_25_23/0.45)]" aria-label="Close the feed list" onclick={() => (drawer = false)}></button>
		</div>
	{/if}

	<main
		class={[
			'min-w-0 flex-col bg-chalk pt-[env(safe-area-inset-top)]',
			openID ? 'hidden lg:flex' : 'flex flex-1',
			openID && 'lg:w-[25rem] lg:shrink-0'
		]}
	>
		<header class="flex h-16 shrink-0 items-center gap-0.5 px-3">
			<button class="icon-btn xl:hidden" aria-label="Show feeds" onclick={() => (drawer = true)}><Icon name="menu" /></button>
			{#if searching}
				<form
					class="flex flex-1 items-center gap-1"
					onsubmit={(e) => {
						e.preventDefault();
						runSearch();
					}}
				>
					<input id="search" class="field min-h-10!" type="search" aria-label="Search articles" placeholder="Search articles" bind:value={search} maxlength="200" />
					<button type="button" class="icon-btn" aria-label="Close search" onclick={() => ((searching = false), (search = ''), query && goto('/'))}><Icon name="close" /></button>
				</form>
			{:else}
				<h1 class="min-w-0 flex-1 truncate px-2 text-lg font-bold" {title}>{title}</h1>
				<button class="icon-btn" aria-label="Search" title="Search (/)" onclick={openSearch}><Icon name="search" /></button>
				{#if !starred}
					<button class="icon-btn" aria-label="Show unread only" aria-pressed={prefs.unreadOnly} title={prefs.unreadOnly ? 'Showing unread only (U)' : 'Showing all articles (U)'} onclick={() => prefs.setUnreadOnly(!prefs.unreadOnly)}>
						<span class={prefs.unreadOnly ? 'text-water' : ''}><Icon name="unread" filled={prefs.unreadOnly} /></span>
					</button>
				{/if}
				<button class="icon-btn" aria-label={prefs.view === 'list' ? 'Show as grid' : 'Show as list'} title={prefs.view === 'list' ? 'Show as grid (V)' : 'Show as list (V)'} onclick={() => prefs.setView(prefs.view === 'list' ? 'grid' : 'list')}>
					<Icon name={prefs.view === 'list' ? 'grid' : 'list'} />
				</button>
				<button class="icon-btn" aria-label="Check for new articles" title="Check for new articles (R)" onclick={refresh}><Icon name="refresh" /></button>
				{#if !starred}
					<button class="icon-btn" aria-label="Mark all read" title="Mark all read (Shift A)" onclick={() => stream.markAllRead()}><Icon name="check" /></button>
				{/if}
			{/if}
		</header>
		{#if feed?.last_error}
			<p class="flex shrink-0 gap-2 bg-bank px-5 py-3 text-sm"><span class="text-danger"><Icon name="warn" size={18} /></span><span>The last check failed: {feed.last_error}. It will be tried again.</span></p>
		{/if}
		{#if stream.waiting > 0 && stream.articles.length && !starred && !query}
			<button class="shrink-0 bg-water px-5 py-2.5 font-semibold text-chalk" onclick={showNew}>
				Show {stream.waiting === 1 ? '1 new article' : `${stream.waiting} new articles`}
			</button>
		{/if}
		<div class="relative min-h-0 flex-1">
			{#if stream.loaded && !stream.articles.length}
				<div class="mx-auto max-w-md px-6 pt-[12vh]">
					{#if query}
						<p class="text-xl font-bold">Nothing matches “{query}”.</p>
						<p class="mt-2 text-ink-soft">Try fewer words. Search covers titles, authors and full text.</p>
					{:else if starred}
						<p class="text-xl font-bold">Nothing starred yet.</p>
						<p class="mt-2 text-ink-soft">Star an article to keep it here.</p>
					{:else if library.loaded && !library.feeds.length}
						<p class="text-2xl font-bold">Follow your first site</p>
						<p class="mt-2 text-ink-soft">Paste the address of a blog, news site or YouTube channel. Moving from another reader? Import the OPML file it exports.</p>
						<div class="mt-6 flex flex-wrap gap-2">
							<button class="btn btn-main" onclick={() => (dialog = 'add')}>Follow a site</button>
							<label class="btn cursor-pointer focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-water">Import OPML<input type="file" accept=".opml,.xml,text/xml" class="sr-only" onchange={importFile} /></label>
						</div>
					{:else if unreadOnly}
						<p class="text-xl font-bold">You've read everything here.</p>
						<button class="btn mt-4" onclick={() => prefs.setUnreadOnly(false)}>Show read articles</button>
					{:else}
						<p class="text-xl font-bold">No articles yet.</p>
						<p class="mt-2 text-ink-soft">They appear as soon as the feed publishes something.</p>
					{/if}
				</div>
			{:else}
				<ArticleList bind:this={list} {openID} view={openID ? 'list' : prefs.view} days={!query} showFeed={!feedID} href={link} />
			{/if}
		</div>
	</main>

	{#if openID}
		<section class="min-w-0 flex-1 pt-[env(safe-area-inset-top)] lg:border-l lg:border-bank-deep" aria-label="Article"><Reader id={openID} onclose={close} /></section>
	{/if}
</div>

{#if dialog === 'add'}
	<AddFeed
		onclose={() => (dialog = null)}
		onadded={(f) => {
			dialog = null;
			goto(`/?feed=${f.id}`);
		}}
	/>
{:else if dialog === 'keys'}
	<Shortcuts onclose={() => (dialog = null)} />
{/if}
{#if editing}<EditItem item={editing} onclose={() => (editing = null)} />{/if}
{#if removing}
	{#if 'feed' in removing}
		<Confirm title="Unfollow {removing.feed.title}?" message="Its articles are deleted too, including starred ones." action="Unfollow" onconfirm={remove} onclose={() => (removing = null)} />
	{:else}
		<Confirm title="Delete {removing.folder.name}?" message="Its feeds and folders are kept and move up one level." action="Delete folder" onconfirm={remove} onclose={() => (removing = null)} />
	{/if}
{/if}
