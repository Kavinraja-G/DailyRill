<script lang="ts">
	import { api, type Feed } from '#lib/api.ts';

	let { feed, size = 20 }: { feed: Feed; size?: number } = $props();
	const url = $derived(feed.icon ? api.iconURL(feed) : '');
	let broken = $state('');
	const letter = $derived(feed.title.match(/[\p{L}\p{N}]/u)?.[0].toUpperCase() ?? '');
</script>

<!-- Decorative: the feed's name is always beside it. -->
<span
	aria-hidden="true"
	style:width="{size}px"
	style:height="{size}px"
	style:font-size="{size * 0.6}px"
	class={['grid shrink-0 place-items-center overflow-hidden rounded-[22%] leading-none font-bold', url && broken !== url ? 'icon' : 'bg-bank-deep text-ink-soft']}
>
	{#if url && broken !== url}
		<img src={url} alt="" loading="lazy" decoding="async" class="size-full object-contain" onerror={() => (broken = url)} />
	{:else}{letter}{/if}
</span>

<style>
	/* Many sites have a dark icon without a background, made for light browser tabs. */
	.icon {
		background: #f1f2f5;
	}
</style>
