<script lang="ts" module>
	import type { Feed, Folder } from '#lib/api.ts';
	export type Editing = { feed: Feed } | { folder: Folder } | { newFolder: true };
</script>

<script lang="ts">
	import { api } from '#lib/api.ts';
	import { library } from '#lib/library.svelte.ts';
	import { folderOptions } from '#lib/tree.ts';
	import Modal from './Modal.svelte';

	let { item, onclose }: { item: Editing; onclose: () => void } = $props();

	// The dialog is created anew for each item, so reading it once is right.
	// svelte-ignore state_referenced_locally
	const feed = 'feed' in item ? item.feed : undefined;
	// svelte-ignore state_referenced_locally
	const folder = 'folder' in item ? item.folder : undefined;
	let name = $state(feed?.title ?? folder?.name ?? '');
	let parent = $state<number | null>(feed?.folder_id ?? folder?.parent_id ?? null);
	let error = $state('');

	async function save(e: SubmitEvent) {
		e.preventDefault();
		try {
			if (feed) {
				const renamed = name.trim() !== feed.title;
				await api.updateFeed(feed.id, { ...(renamed && { title: name }), folder_id: parent });
			} else if (folder) await api.updateFolder(folder.id, { name, parent_id: parent });
			else await api.createFolder(name, parent);
			await library.load();
			onclose();
		} catch (e) {
			error = (e as Error).message;
		}
	}
</script>

<Modal title={feed ? 'Edit feed' : folder ? 'Edit folder' : 'New folder'} {onclose}>
	<form onsubmit={save} class="space-y-4">
		<label class="block">
			<span class="mb-1 block font-semibold">Name</span>
			<!-- svelte-ignore a11y_autofocus -->
			<input class="field" bind:value={name} required={!feed} maxlength="200" autofocus />
			{#if feed}<span class="mt-1 block text-sm text-ink-soft">Leave empty to use the site's own name.</span>{/if}
		</label>
		<label class="block">
			<span class="mb-1 block font-semibold">{feed ? 'Folder' : 'Inside'}</span>
			<select class="field" bind:value={parent}>
				<option value={null}>{feed ? 'No folder' : 'Top level'}</option>
				{#each folderOptions(library.folders, folder?.id) as f (f.id)}<option value={f.id}>{f.label}</option>{/each}
			</select>
		</label>
		{#if feed}<p class="text-sm break-all text-ink-soft">{feed.url}</p>{/if}
		{#if error}<p role="alert" class="text-danger">{error}</p>{/if}
		<button class="btn btn-main w-full">{feed || folder ? 'Save changes' : 'Create folder'}</button>
	</form>
</Modal>
