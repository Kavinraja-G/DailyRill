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
	import ImportButton from '#lib/components/ImportButton.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import Segments from '#lib/components/Segments.svelte';
	import Shortcuts from '#lib/components/Shortcuts.svelte';
	import Sidebar from '#lib/components/Sidebar.svelte';
	import { lazy } from '#lib/lazy.ts';
	import { library } from '#lib/library.svelte.ts';
	import { openLink } from '#lib/platform.ts';
	import { prefs } from '#lib/session.svelte.ts';
	import { MANY, stream } from '#lib/stream.svelte.ts';
	import { FAR, swipe } from '#lib/swipe.ts';
	import { plural } from '#lib/text.ts';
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
	/** How far a finger pulled the list down. */
	let pulled = $state(0);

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
		return api.onNews(() => {
			// The next event brings another chance if this fails.
			Promise.all([library.load(), stream.checkForNew()]).catch(() => {});
		});
	});

	function link(article?: number) {
		const p = new URLSearchParams(params.toString());
		if (article) p.set('article', String(article));
		else p.delete('article');
		p.delete('settings');
		return p.size ? '/?' + p : '/';
	}
	// Settings open over whatever is on screen. An empty section means the menu.
	const settings = $derived(params.get('settings'));
	function settingsLink(section: string) {
		const p = new URLSearchParams(params.toString());
		p.delete('error');
		p.set('settings', section);
		return '/?' + p;
	}
	const close = () => goto(link(), { replace: true, reset: false });
	const closeSettings = () => goto(link(openID), { replace: true, reset: false });

	async function step(by: number) {
		const i = stream.articles.findIndex((a) => a.id === openID);
		const next = stream.articles[i < 0 ? 0 : i + by];
		// The list does this itself, but on phones it is hidden behind the article.
		if (i + by > stream.articles.length - 10) stream.loadMore();
		if (!next) return;
		await goto(link(next.id), { replace: !!openID, reset: false });
		await tick();
		list?.reveal(next.id);
	}

	// Back in the list, show where reading stopped. Its size is known two frames later.
	let last: number | undefined;
	$effect(() => {
		const closed = openID ? undefined : last;
		last = openID;
		if (closed) requestAnimationFrame(() => requestAnimationFrame(() => list?.reveal(closed)));
	});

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
		if (e.ctrlKey || e.metaKey || e.altKey || document.querySelector('dialog[open], [role=menu], [data-panel]')) return;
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
			'+': () => prefs.resize(1),
			'=': () => prefs.resize(1), // the same key without Shift
			'-': () => prefs.resize(-1),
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
</script>

<svelte:window {onkeydown} />
<svelte:head><title>{library.tree.unread ? `(${library.tree.unread}) ` : ''}{title} - {APP_NAME}</title></svelte:head>

{#snippet sidebar()}
	<Sidebar
		{feedID}
		{folderID}
		view={scope}
		settingsHref={settingsLink('')}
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
			<button class="flex-1 bg-black/55" aria-label="Close the feed list" onclick={() => (drawer = false)}></button>
		</div>
	{/if}

	<main
		class={[
			'min-w-0 flex-col bg-chalk pt-[env(safe-area-inset-top)]',
			openID ? 'hidden lg:flex' : 'flex flex-1',
			openID && 'lg:w-[25rem] lg:shrink-0'
		]}
	>
		<header class="@container shrink-0 px-3 pt-3 pb-2">
			<div class="flex flex-wrap items-center gap-x-3 gap-y-1">
				<div class="flex h-10 min-w-0 grow basis-full items-center @3xl:basis-0">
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
						<button class="icon-btn" aria-label="Check for new articles" title="Check for new articles (R)" onclick={refresh}><Icon name="refresh" /></button>
					{/if}
				</div>
				{#if !starred && !query}
					<div class="ml-2 @3xl:ml-0">
						<Segments
							label="Which articles to show"
							options={[
								{ value: 'unread', label: 'Unread' },
								{ value: 'all', label: 'All' }
							]}
							value={prefs.unreadOnly ? 'unread' : 'all'}
							onchange={(v) => prefs.setUnreadOnly(v === 'unread')}
						/>
					</div>
				{/if}
				<div class={['flex items-center gap-2', starred || query ? 'ml-2 @3xl:ml-0' : 'ml-auto @3xl:ml-0']}>
					{#if !starred && !query}
						<button class="btn min-h-9! bg-transparent! px-2.5! text-sm text-ink-soft hover:text-ink" title="Mark all read (Shift A)" onclick={() => stream.markAllRead()}>
							<!-- Beside the layout switch, a phone has no room for the words. -->
							<Icon name="check" size={18} /><span class={openID ? '' : 'sr-only @sm:not-sr-only'}>Mark all read</span>
						</button>
					{/if}
					{#if !openID}
						<Segments
							label="Layout"
							options={[
								{ value: 'list', label: 'List', icon: 'list' },
								{ value: 'grid', label: 'Grid', icon: 'grid' }
							]}
							value={prefs.view}
							onchange={(v) => prefs.setView(v)}
						/>
					{/if}
				</div>
			</div>
		</header>
		{#if feed?.last_error}
			<p class="flex shrink-0 gap-2 bg-bank px-5 py-3 text-sm"><span class="text-danger"><Icon name="warn" size={18} /></span><span>The last check failed: {feed.last_error}. It will be tried again.</span></p>
		{/if}
		{#if stream.waiting > 0 && stream.articles.length && !starred && !query}
			<button class="shrink-0 bg-water px-5 py-2.5 font-semibold text-chalk" onclick={showNew}>
				Show {stream.waiting < MANY ? plural(stream.waiting, 'new article') : `${MANY}+ new articles`}
			</button>
		{/if}
		<div class="relative min-h-0 flex-1 overflow-hidden" {@attach swipe('down', (by) => (pulled = by), refresh)}>
			{#if pulled}
				<span aria-hidden="true" class={['absolute inset-x-0 top-3 flex justify-center', pulled < FAR ? 'text-bed' : 'text-water']} style:rotate="{pulled * 2}deg">
					<Icon name="refresh" size={24} />
				</span>
			{/if}
			<div class={['h-full', !pulled && 'transition-[translate]']} style:translate="0 {Math.min(pulled / 2, 60)}px">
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
							<p class="mt-2 text-ink-soft">Paste the address of a blog, news site or YouTube channel. Moving from another reader or server? Import the file it exports.</p>
							<div class="mt-6 flex flex-wrap gap-2">
								<button class="btn btn-main" onclick={() => (dialog = 'add')}>Follow a site</button>
								<ImportButton onstart={() => goto('/?settings=import-export')} />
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
		</div>
	</main>

	{#if openID}
		<section class="min-w-0 flex-1 pt-[env(safe-area-inset-top)] lg:border-l lg:border-bank-deep" aria-label="Article"><Reader id={openID} onclose={close} onstep={step} /></section>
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
	<Modal title="Keyboard shortcuts" onclose={() => (dialog = null)}><Shortcuts /></Modal>
{/if}
{#if settings !== null}
	{#await lazy(import('#lib/components/settings/SettingsDialog.svelte'), closeSettings) then part}
		{#if part}<part.default section={settings} href={settingsLink} onclose={closeSettings} />{/if}
	{/await}
{/if}
{#if editing}<EditItem item={editing} onclose={() => (editing = null)} />{/if}
{#if removing}
	{#if 'feed' in removing}
		<Confirm title="Unfollow {removing.feed.title}?" message="Its articles are deleted too, including starred ones." action="Unfollow" onconfirm={remove} onclose={() => (removing = null)} />
	{:else}
		<Confirm title="Delete {removing.folder.name}?" message="Its feeds and folders are kept and move up one level." action="Delete folder" onconfirm={remove} onclose={() => (removing = null)} />
	{/if}
{/if}
