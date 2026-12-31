<script lang="ts">
	import TextControls from './TextControls.svelte';

	let open = $state(false);
	let root: HTMLElement;
	let button: HTMLButtonElement;
</script>

<svelte:window
	onpointerdown={(e) => {
		if (open && !root.contains(e.target as Node)) open = false;
	}}
	onkeydown={(e) => {
		if (open && e.key === 'Escape') {
			open = false;
			button.focus();
		}
	}}
/>

<div bind:this={root} class="relative">
	<button bind:this={button} class={['icon-btn', open && 'bg-bank-deep text-ink!']} aria-label="Text options" title="Text options" aria-expanded={open} onclick={() => (open = !open)}>
		<span aria-hidden="true" class="font-serif text-lg font-semibold">Aa</span>
	</button>
	{#if open}
		<!-- data-panel tells the page's shortcuts that Escape closes this first. -->
		<div data-panel class="fixed inset-x-3 bottom-[calc(env(safe-area-inset-bottom)+4rem)] z-20 rounded-xl border border-bed bg-chalk p-4 sm:absolute sm:inset-x-auto sm:bottom-auto sm:top-12 sm:right-0 sm:w-88">
			<TextControls />
		</div>
	{/if}
</div>
