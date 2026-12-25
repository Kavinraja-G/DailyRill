<script lang="ts">
	import { toasts } from '#lib/toast.svelte.ts';
</script>

<div aria-live="polite" class="pointer-events-none fixed inset-x-0 bottom-6 z-50 flex justify-center px-4">
	{#if toasts.message}<p class="rounded-lg bg-ink px-4 py-2.5 font-semibold text-chalk">{toasts.message}</p>{/if}
</div>
