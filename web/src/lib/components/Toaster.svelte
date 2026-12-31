<script lang="ts">
	import { toasts } from '#lib/toast.svelte.ts';
</script>

<!-- On phones, the buttons of an open article are below. -->
<div aria-live="polite" class="pointer-events-none fixed inset-x-0 bottom-[calc(env(safe-area-inset-bottom)+4.5rem)] z-50 flex justify-center px-4 sm:bottom-6">
	{#if toasts.message}
		<div class="flex items-center gap-2 rounded-lg bg-ink px-4 font-semibold text-chalk">
			<p class="py-2.5">{toasts.message}</p>
			{#if toasts.undo}
				<button
					class="pointer-events-auto -mr-2 min-h-11 rounded-md px-3 underline underline-offset-4 focus-visible:outline-chalk"
					onclick={() => {
						toasts.message = '';
						toasts.undo?.();
					}}>Undo</button
				>
			{/if}
		</div>
	{/if}
</div>
