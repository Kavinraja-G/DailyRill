<script lang="ts" module>
	export interface MenuItem {
		label: string;
		onselect: () => void;
		danger?: boolean;
	}
</script>

<script lang="ts">
	import { lazy } from '#lib/lazy.ts';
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
	{#await lazy(import('./MenuPopup.svelte'), () => (open = false)) then part}
		{#if part}<part.default anchor={button} {items} onclose={() => (open = false)} />{/if}
	{/await}
{/if}
