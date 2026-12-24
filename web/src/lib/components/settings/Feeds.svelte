<script lang="ts">
	import { onMount } from 'svelte';
	import { api } from '#lib/api.ts';
	import Section from './Section.svelte';
	import { library } from '#lib/library.svelte.ts';
	import { saveFile } from '#lib/platform.ts';
	import { Task } from '#lib/task.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const task = new Task();
	const failing = $derived(library.feeds.filter((f) => f.last_error));
	const plural = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`;

	onMount(() => void library.load().catch(toasts.error));

	function importFile(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		task.run(async () => {
			const { added, skipped } = await api.importOPML(file);
			input.value = '';
			await library.load();
			toasts.show(`Added ${plural(added, 'feed')}` + (skipped ? `, skipped ${skipped} you already follow` : ''));
		});
	}
</script>

<Section title="Feeds">
	{#if library.loaded}
		<p>
			You follow {plural(library.feeds.length, 'feed')}{library.folders.length ? ` in ${plural(library.folders.length, 'folder')}` : ''}.
		</p>
	{/if}
	{#if failing.length}
		<section>
			<h3 class="font-semibold">Feeds that could not be loaded</h3>
			<p class="mt-1 text-ink-soft">DailyRill keeps trying, less and less often.</p>
			<ul class="mt-3 divide-y divide-bank-deep">
				{#each failing as f (f.id)}
					<li class="flex items-center gap-4 py-3">
						<span class="min-w-0 flex-1">
							<a href="/?feed={f.id}" class="block truncate font-semibold hover:text-water">{f.title}</a>
							<span class="block text-sm text-ink-soft first-letter:uppercase">{f.last_error}</span>
						</span>
						<button class="btn" disabled={task.busy} onclick={() => task.run(() => api.refresh(f.id), `Checking ${f.title}`)}>Try now</button>
					</li>
				{/each}
			</ul>
		</section>
	{/if}
	<section>
		<h3 class="font-semibold">Move feeds between readers</h3>
		<p class="mt-1 text-ink-soft">OPML is the file format feed readers use for this. It holds your feeds and folders, not your articles.</p>
		<div class="mt-4 flex flex-wrap gap-2">
			<label class="btn cursor-pointer has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-water">
				Import OPML<input type="file" accept=".opml,.xml,text/xml" class="sr-only" onchange={importFile} disabled={task.busy} />
			</label>
			<button class="btn" disabled={task.busy} onclick={() => task.run(async () => saveFile('dailyrill-feeds.opml', await api.exportOPML()))}>Export OPML</button>
		</div>
	</section>
</Section>
