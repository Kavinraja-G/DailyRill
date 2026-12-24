<script lang="ts">
	import { DropdownMenu } from 'bits-ui';
	import type { MenuItem } from './Menu.svelte';

	let { anchor, items, onclose }: { anchor: HTMLButtonElement; items: MenuItem[]; onclose: () => void } = $props();
</script>

<DropdownMenu.Root open onOpenChange={(open) => !open && onclose()}>
	<!-- Inside an open dialog, only its own content is visible and usable. -->
	<DropdownMenu.Portal to={anchor.closest('dialog') ?? undefined}>
		<DropdownMenu.Content
			customAnchor={anchor}
			align="end"
			sideOffset={4}
			onCloseAutoFocus={(e) => {
				e.preventDefault();
				anchor.focus();
			}}
			onInteractOutside={(e) => {
				// The button itself closes the menu; do not close and reopen it.
				if (anchor.contains(e.target as Node)) e.preventDefault();
			}}
			class="z-50 min-w-48 rounded-lg border border-bed bg-chalk p-1 text-[0.9375rem] outline-none"
		>
			{#each items as item (item.label)}
				<DropdownMenu.Item
					onSelect={item.onselect}
					class={[
						'flex min-h-10 cursor-pointer items-center rounded-md px-3 outline-none data-highlighted:bg-bank-deep',
						item.danger && 'text-danger'
					]}
				>
					{item.label}
				</DropdownMenu.Item>
			{/each}
		</DropdownMenu.Content>
	</DropdownMenu.Portal>
</DropdownMenu.Root>
