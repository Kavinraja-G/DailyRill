<script lang="ts">
	import Modal from './Modal.svelte';
	let { onclose }: { onclose: () => void } = $props();
	const keys = [
		['J', 'Next article'],
		['K', 'Previous article'],
		['O', 'Open on the website'],
		['S', 'Star or unstar'],
		['M', 'Mark read or unread'],
		['Shift A', 'Mark everything in view read'],
		['U', 'Show unread only, or all'],
		['V', 'Switch between list and grid'],
		['R', 'Check all feeds now'],
		['N', 'Follow a site'],
		['/', 'Search'],
		['Esc', 'Close the article'],
		['?', 'Show these shortcuts']
	];
</script>

<Modal title="Keyboard shortcuts" {onclose}>
	<dl class="grid grid-cols-[auto_1fr] items-center gap-x-5 gap-y-2">
		{#each keys as [key, what] (key)}
			<dt><kbd class="inline-block min-w-8 rounded-md bg-bank-deep px-2 py-1 text-center font-sans text-sm font-semibold">{key}</kbd></dt>
			<dd>{what}</dd>
		{/each}
	</dl>
</Modal>
