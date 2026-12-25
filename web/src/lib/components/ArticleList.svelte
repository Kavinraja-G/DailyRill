<script lang="ts">
	import type { Article } from '#lib/api.ts';
	import { library } from '#lib/library.svelte.ts';
	import { layOut, streamPath, visible } from '#lib/rows.ts';
	import type { View } from '#lib/session.svelte.ts';
	import { stream } from '#lib/stream.svelte.ts';
	import { longTime, shortTime } from '#lib/time.ts';
	import FeedIcon from './FeedIcon.svelte';
	import Icon from './Icon.svelte';

	let {
		openID,
		view,
		days,
		showFeed,
		href
	}: { openID?: number; view: View; days: boolean; showFeed: boolean; href: (article: number) => string } = $props();

	const CARD_ROW = 316;
	const OVERSCAN = 600;

	let box: HTMLDivElement;
	let width = $state(0);
	let height = $state(0);
	let scroll = $state(0);

	const articles = $derived(stream.articles);
	const wide = $derived(width > 640);
	const columns = $derived(view === 'grid' ? Math.max(1, Math.floor(width / 270)) : 1);
	const layout = $derived(layOut(articles, columns, view === 'grid' ? CARD_ROW : wide ? 90 : 100, days));
	const shown = $derived(visible(layout.rows, scroll - OVERSCAN, scroll + height + OVERSCAN));

	$effect(() => {
		if (stream.more && !stream.loading && !stream.failed && scroll + height > layout.height - 1500) stream.loadMore();
	});

	export function toTop() {
		box?.scrollTo(0, 0);
	}

	/** Scrolls just enough to show an article, for keyboard use. */
	export function reveal(id: number) {
		const row = layout.rows.find((r) => r.kind === 'articles' && r.items.some((a) => a.id === id));
		if (!row) return;
		const margin = 60;
		if (row.top - margin < box.scrollTop) box.scrollTop = row.top - margin;
		else if (row.top + row.height + margin > box.scrollTop + height) box.scrollTop = row.top + row.height + margin - height;
	}

	const wet = (i: number) => {
		const a = articles[Math.min(Math.max(i, 0), articles.length - 1)];
		return !!a && !a.read;
	};
	// A gentle, stable curve for each article; the open one pulls the stream towards it.
	const bend = (a: Article) => (a.id === openID ? 8 : ((a.id * 7) % 7) - 3);
</script>

{#snippet piece(before: boolean, here: boolean, after: boolean, bend: number)}
	<svg class="stream" viewBox="0 0 32 100" preserveAspectRatio="none" aria-hidden="true">
		<path d={streamPath(before, here, after, bend)} class={here ? 'fill-water' : 'fill-bed'} />
	</svg>
{/snippet}

{#snippet meta(a: Article)}
	{const feed = $derived(showFeed ? library.feed(a.feed_id) : undefined)}
	<span class="flex min-w-0 gap-3 text-sm text-ink-soft">
		{#if feed}<span class="flex min-w-0 items-center gap-1.5"><FeedIcon {feed} size={16} /><span class="truncate">{feed.title}</span></span>{/if}
		<time datetime={a.published_at} title={longTime(a.published_at)} class="shrink-0">{shortTime(a.published_at)}</time>
		{#if a.starred && view === 'grid'}<span class="ml-auto text-kingfisher"><Icon name="star" filled size={18} /><span class="sr-only">Starred</span></span>{/if}
	</span>
{/snippet}

<div
	bind:this={box}
	bind:clientWidth={width}
	bind:clientHeight={height}
	onscroll={() => (scroll = box.scrollTop)}
	class="h-full overflow-y-auto overscroll-contain"
>
	<div class="relative" style:height="{layout.height}px">
		{#each shown as row (row.key)}
			<div class="absolute inset-x-0" style:top="{row.top}px" style:height="{row.height}px">
				{#if row.kind === 'day'}
					{#if view === 'list'}{@render piece(wet(row.next - 1), wet(row.next), wet(row.next), 0)}{/if}
					<h2 class={['flex h-full items-end pb-1.5 text-sm font-bold', view === 'list' ? 'pl-11' : 'pl-4']}>{row.label}</h2>
				{:else if view === 'list'}
					{const a = $derived(row.items[0])}
					{@render piece(wet(row.first - 1), !a.read, wet(row.first + 1), bend(a))}
					{#if a.starred}<span class="pebble" style:left="{0.5 + 0.55 + bend(a) / 16}rem"></span>{/if}
					<a
						href={href(a.id)}
						data-sveltekit-reset="false"
						aria-current={a.id === openID ? 'true' : undefined}
						class={['mr-2 ml-9 flex h-full items-center gap-3 rounded-lg py-2 pr-2 pl-2', a.id === openID ? 'bg-water-pale' : 'hover:bg-bank']}
					>
						<span class="flex min-w-0 flex-1 flex-col gap-1">
							{@render meta(a)}
							<span class={[wide ? 'truncate' : 'line-clamp-2', 'leading-snug', a.read ? 'text-ink-soft' : 'font-semibold']}>
								{#if !a.read}<span class="sr-only">Unread:</span>{/if}
								{#if a.starred}<span class="sr-only">Starred:</span>{/if}
								{a.title}
							</span>
							{#if wide}<span class="truncate text-sm text-ink-soft">{a.excerpt}</span>{/if}
						</span>
						{#if a.image_url}
							<img src={a.image_url} alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" class={['h-16 w-20 shrink-0 rounded-md bg-bank object-cover', a.read && 'opacity-60']} onerror={(e) => ((e.currentTarget as HTMLElement).hidden = true)} />
						{/if}
					</a>
				{:else}
					<div class="grid h-full gap-4 px-4 pb-4" style:grid-template-columns="repeat({columns}, minmax(0, 1fr))">
						{#each row.items as a (a.id)}
							<a href={href(a.id)} data-sveltekit-reset="false" class="flex min-h-0 flex-col overflow-hidden rounded-lg bg-bank hover:bg-bank-deep">
								<!-- The picture takes whatever room the text leaves. Without one, the headline carries the card. -->
								{#if a.image_url}
									<img src={a.image_url} alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" class={['min-h-0 w-full flex-1 object-cover', a.read && 'opacity-60']} onerror={(e) => ((e.currentTarget as HTMLElement).hidden = true)} />
								{/if}
								<span class={['h-1 shrink-0', a.read ? 'bg-bed/40' : 'bg-water']}></span>
								<span class={['flex flex-col gap-2 p-4', !a.image_url && 'min-h-0 flex-1']}>
									<span class={[a.image_url ? 'line-clamp-3 leading-snug' : 'line-clamp-4 text-xl leading-tight', a.read ? 'text-ink-soft' : 'font-semibold']}>
										{#if !a.read}<span class="sr-only">Unread:</span>{/if}{a.title}
									</span>
									{#if !a.image_url}<span class="line-clamp-6 text-sm leading-normal text-ink-soft">{a.excerpt}</span>{/if}
									<span class="mt-auto">{@render meta(a)}</span>
								</span>
							</a>
						{/each}
					</div>
				{/if}
			</div>
		{/each}
	</div>
	{#if stream.failed}
		<div class="p-6 text-center" role="alert">
			<p>{stream.failed}</p>
			<button class="btn mt-3" onclick={() => (stream.articles.length ? stream.loadMore() : stream.reload())}>Try again</button>
		</div>
	{/if}
</div>

<style>
	.stream {
		position: absolute;
		left: 0.5rem;
		top: 0;
		width: 2rem;
		/* Overlaps the next piece by a hair, so no seam shows between them. */
		height: calc(100% + 0.5px);
		pointer-events: none;
	}
	.stream path {
		transition:
			d 0.35s ease-out,
			fill 0.35s;
	}
	.pebble {
		position: absolute;
		top: 50%;
		width: 0.875rem;
		height: 0.75rem;
		border-radius: 55% 45% 50% 50%;
		background: var(--kingfisher);
		translate: 0 -50%;
		box-shadow: 0 0 0 2px var(--chalk);
		transition: left 0.35s ease-out;
	}
</style>
