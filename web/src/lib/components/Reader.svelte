<script lang="ts">
	import { api, type Article, type ArticleDetail } from '#lib/api.ts';
	import { library } from '#lib/library.svelte.ts';
	import { share } from '#lib/platform.ts';
	import { stream } from '#lib/stream.svelte.ts';
	import { swipe } from '#lib/swipe.ts';
	import { longTime } from '#lib/time.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { prefs } from '#lib/session.svelte.ts';
	import Icon from './Icon.svelte';
	import TextOptions from './TextOptions.svelte';

	let { id, onclose, onstep }: { id: number; onclose: () => void; onstep: (by: 1 | -1) => void } = $props();
	let detail = $state<ArticleDetail>();
	let error = $state('');
	let box: HTMLElement;

	// The list's copy when there is one, so that both always show the same state.
	const article = $derived<Article | undefined>(stream.articles.find((a) => a.id === id) ?? (detail?.id === id ? detail : undefined));
	const place = $derived(stream.articles.findIndex((a) => a.id === id));
	const feed = $derived(article && library.feed(article.feed_id));
	const canStep = (by: 1 | -1) => place >= 0 && !!stream.articles[place + by];
	/** How far a finger moved the text. */
	let moved = $state(0);

	$effect(() => {
		const wanted = id;
		error = '';
		api.article(wanted).then(
			(d) => {
				if (wanted !== id) return;
				detail = d;
				box.scrollTop = 0;
				const a = stream.articles.find((a) => a.id === wanted) ?? detail;
				stream.setRead(a, true);
			},
			(e) => {
				if (wanted === id) error = e.message;
			}
		);
	});

	async function shareIt(a: Article) {
		const result = await share(a.title, a.url);
		if (result === 'copied') toasts.show('Link copied');
		if (result === 'failed') toasts.show('The link could not be copied');
	}
</script>

<!-- On phones, the buttons are at the bottom, where a thumb reaches them. -->
<article class="@container flex h-full flex-col bg-chalk max-sm:flex-col-reverse" aria-busy={detail?.id !== id && !error}>
	<div class="flex min-h-16 shrink-0 items-center gap-1 px-3 max-sm:min-h-14 max-sm:border-t max-sm:border-bank-deep max-sm:pb-[env(safe-area-inset-bottom)]">
		<button class="icon-btn" aria-label="Close article" title="Close (Esc)" onclick={onclose}>
			<span class="lg:hidden"><Icon name="back" /></span><span class="hidden lg:block"><Icon name="close" /></span>
		</button>
		<button class="icon-btn" aria-label="Previous article" title="Previous (K)" disabled={!canStep(-1)} onclick={() => onstep(-1)}><Icon name="up" /></button>
		<button class="icon-btn mr-auto" aria-label="Next article" title="Next (J)" disabled={!canStep(1)} onclick={() => onstep(1)}><Icon name="down" /></button>
		<TextOptions />
		{#if article}
			{const a = $derived(article)}
			<button class={['icon-btn @xl:flex @xl:w-auto @xl:gap-2 @xl:px-3 @xl:text-sm @xl:font-semibold', !a.read && 'text-ink!']} aria-pressed={!a.read} title="Keep unread (M)" onclick={() => stream.setRead(a, !a.read)}>
				<span class={!a.read ? 'text-water' : ''}><Icon name="unread" filled={!a.read} /></span><span class="sr-only @xl:not-sr-only">Keep unread</span>
			</button>
			<button class="icon-btn" aria-pressed={a.starred} aria-label="Star" title="Star (S)" onclick={() => stream.setStarred(a, !a.starred)}>
				<span class={a.starred ? 'text-kingfisher' : ''}><Icon name="star" filled={a.starred} /></span>
			</button>
			{#if a.url}
				<button class="icon-btn" aria-label="Share" title="Share" onclick={() => shareIt(a)}><Icon name="share" /></button>
				<a class="icon-btn" href={a.url} target="_blank" rel="noopener noreferrer" aria-label="Open on the website" title="Open on the website (O)"><Icon name="open" /></a>
			{/if}
		{/if}
	</div>
	<div
		bind:this={box}
		class="min-h-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain"
		{@attach swipe(
			'sideways',
			(by) => (moved = canStep(by < 0 ? 1 : -1) ? by : by / 5),
			(by) => canStep(by < 0 ? 1 : -1) && onstep(by < 0 ? 1 : -1)
		)}
	>
		{#if error}
			<p role="alert" class="p-8">{error}</p>
		{:else if article}
			<div class={['mx-auto max-w-(--article-width) px-6 pt-6 pb-24', !moved && 'transition-[translate]']} style={prefs.articleStyle} style:translate="{moved}px">
				<header class="mb-8">
					<h1 class="font-(family-name:--article-font) text-[1.75rem] leading-tight font-bold text-balance sm:text-4xl">
						{#if article.url}<a href={article.url} target="_blank" rel="noopener noreferrer" class="hover:text-water">{article.title}</a>{:else}{article.title}{/if}
					</h1>
					<p class="mt-4 text-ink-soft">
						{#if feed}<a href="/?feed={feed.id}" class="font-semibold text-ink hover:text-water">{feed.title}</a>{/if}
						{#if article.author}<span class="block">{article.author}</span>{/if}
						<time class="block" datetime={article.published_at}>{longTime(article.published_at)}</time>
					</p>
				</header>
				{#if detail?.id === id}
					{#if detail.content}
						<!-- Sanitised by the server before it was stored (internal/feed/sanitise.go). -->
						<div class="prose">{@html detail.content}</div>
					{:else}
						<p>This feed sends only headlines.</p>
					{/if}
					{#if article.url}
						<p class="mt-12"><a class="btn" href={article.url} target="_blank" rel="noopener noreferrer"><Icon name="open" size={18} />Read on the website</a></p>
					{/if}
				{/if}
			</div>
		{/if}
	</div>
</article>
