<script lang="ts" module>
	export interface MenuItem {
		label: string;
		onselect: () => void;
		danger?: boolean;
	}
</script>

<script lang="ts">
	import Icon from './Icon.svelte';

	let { label, items }: { label: string; items: MenuItem[] } = $props();
	let button = $state<HTMLButtonElement>();
	let open = $state(false);
</script>

<button bind:this={button} class="icon-btn" aria-label={label} aria-haspopup="menu" aria-expanded={open} onclick={() => (open = !open)}>
	<Icon name="more" />
</button>
<!-- Loaded on first use: with hundreds of feeds, most menus are never opened. -->
{#if open && button}
	{#await import('./MenuPopup.svelte') then { default: MenuPopup }}
		<MenuPopup anchor={button} {items} onclose={() => (open = false)} />
	{/await}
{/if}
