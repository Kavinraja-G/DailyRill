<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';

	let {
		title,
		sticky = false,
		onclose,
		children
	}: {
		title: string;
		/** Stays open when someone clicks beside it, for what is shown only once. */
		sticky?: boolean;
		onclose: () => void;
		children: Snippet;
	} = $props();
	const id = $props.id(); // one dialog can open over another
	let dialog: HTMLDialogElement;

	$effect(() => dialog.showModal());
</script>

<dialog
	bind:this={dialog}
	{onclose}
	closedby={sticky ? 'none' : undefined}
	onclick={(e) => !sticky && e.target === dialog && dialog.close()}
	aria-labelledby={id}
	class="w-[min(30rem,calc(100vw-2rem))] rounded-xl bg-chalk text-ink"
>
	<div class="p-6">
		<div class="mb-4 flex items-start justify-between gap-4">
			<h2 {id} class="text-xl font-bold">{title}</h2>
			<button class="icon-btn -mt-1.5 -mr-2" aria-label="Close" onclick={() => dialog.close()}>
				<Icon name="close" />
			</button>
		</div>
		{@render children()}
	</div>
</dialog>
