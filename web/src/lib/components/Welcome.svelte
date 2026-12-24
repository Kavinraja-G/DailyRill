<script lang="ts">
	import type { Snippet } from 'svelte';
	import { APP_NAME } from '#lib/app.ts';
	import Logo from './Logo.svelte';
	let { title, children }: { title: string; children: Snippet } = $props();
</script>

<svelte:head><title>{title} - {APP_NAME}</title></svelte:head>

<main class="relative grid h-full overflow-y-auto bg-chalk sm:grid-cols-[minmax(6rem,34%)_1fr]">
	<svg class="absolute inset-0 h-full w-24 sm:static sm:w-full" viewBox="0 0 300 900" preserveAspectRatio="xMidYMid slice" aria-hidden="true">
		<rect width="300" height="900" class="fill-bank" />
		<path class="fill-water" d="M128 0C118 120 214 170 206 290S66 440 74 590s112 170 96 310h64c14-150-92-190-98-300S268 440 274 300 176 130 186 0Z" />
		<ellipse cx="216" cy="306" rx="17" ry="14" class="fill-kingfisher" />
		<ellipse cx="98" cy="560" rx="12" ry="10" class="fill-bank" />
		<ellipse cx="124" cy="634" rx="15" ry="12" class="fill-bank" />
	</svg>
	<div class="relative ml-24 flex items-center px-6 py-10 sm:ml-0 sm:px-16">
		<div class="w-full max-w-sm">
			<p class="mb-10 flex items-center gap-2.5 text-xl font-extrabold tracking-tight"><Logo size={30} />{APP_NAME}</p>
			<h1 class="mb-6 text-3xl font-extrabold tracking-tight">{title}</h1>
			{@render children()}
		</div>
	</div>
</main>
