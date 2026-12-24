<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';

	let { title, onclose, children }: { title: string; onclose: () => void; children: Snippet } = $props();
	let dialog: HTMLDialogElement;

	$effect(() => dialog.showModal());
</script>

<dialog
	bind:this={dialog}
	{onclose}
	onclick={(e) => e.target === dialog && dialog.close()}
	aria-labelledby="modal-title"
	class="w-[min(30rem,calc(100vw-2rem))] rounded-xl bg-chalk text-ink"
>
	<div class="p-6">
		<div class="mb-4 flex items-start justify-between gap-4">
			<h2 id="modal-title" class="text-xl font-bold">{title}</h2>
			<button class="icon-btn -mt-1.5 -mr-2" aria-label="Close" onclick={() => dialog.close()}>
				<Icon name="close" />
			</button>
		</div>
		{@render children()}
	</div>
</dialog>
