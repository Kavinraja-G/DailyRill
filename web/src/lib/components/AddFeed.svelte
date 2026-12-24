<script lang="ts">
	import { api, type Feed } from '#lib/api.ts';
	import { library } from '#lib/library.svelte.ts';
	import { folderOptions } from '#lib/tree.ts';
	import Modal from './Modal.svelte';

	let { onclose, onadded }: { onclose: () => void; onadded: (feed: Feed) => void } = $props();
	let address = $state('');
	let folder = $state<number | null>(null);
	let choices = $state<{ url: string; title: string }[]>([]);
	let busy = $state(false);
	let error = $state('');

	async function run(work: () => Promise<void>) {
		busy = true;
		error = '';
		try {
			await work();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}

	const follow = (url: string) =>
		run(async () => {
			const feed = await api.follow(url, folder);
			await library.load();
			onadded(feed);
		});

	const find = () =>
		run(async () => {
			choices = [];
			const found = await api.discover(address);
			if (found.length === 1) await follow(found[0].url);
			else choices = found;
		});
</script>

<Modal title="Follow a site" {onclose}>
	<form
		onsubmit={(e) => {
			e.preventDefault();
			find();
		}}
		class="space-y-4"
	>
		<label class="block">
			<span class="mb-1 block font-semibold">Website or feed address</span>
			<!-- svelte-ignore a11y_autofocus -->
			<input class="field" bind:value={address} required autofocus inputmode="url" autocapitalize="off" autocomplete="off" spellcheck="false" placeholder="example.com" />
		</label>
		{#if library.folders.length}
			<label class="block">
				<span class="mb-1 block font-semibold">Folder</span>
				<select class="field" bind:value={folder}>
					<option value={null}>No folder</option>
					{#each folderOptions(library.folders) as f (f.id)}<option value={f.id}>{f.label}</option>{/each}
				</select>
			</label>
		{/if}
		{#if error}<p role="alert" class="text-danger">{error}</p>{/if}
		{#if choices.length}
			<div>
				<p class="mb-2 font-semibold">This site has several feeds. Pick one:</p>
				<ul class="space-y-1">
					{#each choices as c (c.url)}
						<li>
							<button type="button" class="w-full rounded-lg bg-bank px-3 py-2 text-left hover:bg-bank-deep" disabled={busy} onclick={() => follow(c.url)}>
								<span class="block font-semibold">{c.title || c.url}</span>
								<span class="block truncate text-sm text-ink-soft">{c.url}</span>
							</button>
						</li>
					{/each}
				</ul>
			</div>
		{/if}
		<button class="btn btn-main w-full" disabled={busy}>{busy ? 'Looking for the feed…' : 'Follow'}</button>
	</form>
</Modal>
