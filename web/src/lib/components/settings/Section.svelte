<script lang="ts">
	import type { Snippet } from 'svelte';
	let { title, children }: { title: string; children: Snippet } = $props();
</script>

<h2 class="mb-6 hidden text-2xl font-extrabold tracking-tight md:block">{title}</h2>
<div class="space-y-9">{@render children()}</div>
