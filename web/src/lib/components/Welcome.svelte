<script lang="ts">
	import type { Snippet } from 'svelte';
	import { APP_NAME } from '#lib/app.ts';
	import Logo from './Logo.svelte';
	let { title, children }: { title: string; children: Snippet } = $props();
</script>

<svelte:head><title>{title} - {APP_NAME}</title></svelte:head>

<main class="flex h-full overflow-y-auto bg-chalk">
	<!-- The logo at the height of the window. Narrow windows crop its left bank. -->
	<svg class="sticky top-0 hidden h-full w-[min(48%,87.5vh)] shrink-0 md:block" viewBox="12 8 42 48" preserveAspectRatio="xMaxYMid slice" aria-hidden="true">
		<path class="fill-bank-deep" d="M12 8H34C34 30 22 34 22 56H12Z" />
		<path class="fill-water" d="M41 10.670A24 24 0 0 1 30 56H29C29 34 41 32 41 10.670Z" />
	</svg>
	<div class="m-auto w-full max-w-md px-6 py-10 sm:px-10">
		<p class="mb-10 flex items-center gap-2.5 text-xl font-extrabold tracking-tight">
			<span class="md:hidden"><Logo size={30} /></span>{APP_NAME}
		</p>
		<h1 class="mb-6 text-3xl font-extrabold tracking-tight">{title}</h1>
		{@render children()}
	</div>
</main>
