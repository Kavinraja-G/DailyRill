<script lang="ts">
	import { api } from '#lib/api.ts';
	import { importer } from '#lib/importer.svelte.ts';
	import { saveFile } from '#lib/platform.ts';
	import { Task } from '#lib/task.svelte.ts';
	import ImportButton from '../ImportButton.svelte';
	import Section from './Section.svelte';

	const task = new Task();
	const row = 'mt-4 flex flex-wrap items-center gap-x-10 gap-y-3';
	const about = 'flex-1 basis-72';
</script>

<Section title="Import &amp; export">
	<section>
		<h3 class="text-lg font-bold">Import</h3>
		<div class={row}>
			<p class={[about, 'text-ink-soft']}>
				Add what is in a file to what you have here. Nothing is removed, and importing a file twice does no harm.
			</p>
			<ImportButton />
		</div>
		<dl class="mt-4 grid gap-x-6 gap-y-2 sm:grid-cols-[auto_1fr]">
			<dt class="font-semibold">DailyRill</dt>
			<dd class="text-ink-soft">The file from “Export everything” below.</dd>
			<dt class="font-semibold">FreshRSS</dt>
			<dd class="text-ink-soft">On its Import/export page, choose “Download user database as SQLite”. Articles, stars and read marks come along.</dd>
			<dt class="font-semibold">Other readers</dt>
			<dd class="text-ink-soft">An OPML file. It has only feeds and folders.</dd>
		</dl>
		{#if importer.step}
			<div class="mt-4" role="status">
				<p>{importer.step === 'uploading' ? 'Uploading' : 'Importing'}… {importer.percent}%</p>
				<progress
					class="mt-2 h-2 w-full appearance-none overflow-hidden rounded-full border-0 bg-bank-deep [&::-moz-progress-bar]:bg-water [&::-webkit-progress-bar]:bg-bank-deep [&::-webkit-progress-value]:bg-water"
					max="100"
					value={importer.percent}
					aria-label="Progress"
				></progress>
				<p class="mt-2 text-sm text-ink-soft">Keep this page open. If it is interrupted, import the same file again: it goes on where it stopped.</p>
			</div>
		{/if}
		{#if importer.error}<p class="mt-4 text-danger" role="alert">{importer.error}</p>{/if}
		{#if importer.result}<p class="mt-4" role="status">{importer.result}</p>{/if}
		{#if importer.notes.length}
			<ul class="mt-2 list-disc space-y-1 pl-5 text-ink-soft">
				{#each importer.notes as note (note)}<li>{note}</li>{/each}
			</ul>
		{/if}
	</section>
	<section>
		<h3 class="text-lg font-bold">Export</h3>
		<div class={row}>
			<div class={about}>
				<h4 class="font-semibold">Everything</h4>
				<p class="mt-1 text-ink-soft">
					Feeds, folders, all articles, what you read and starred, and your display settings. Import it into any DailyRill, for example when you move to
					another server. Your password is not in it, but the addresses of private feeds are, so keep it to yourself.
				</p>
			</div>
			<a href={api.exportURL()} download class="btn">Export everything</a>
		</div>
		<div class={[row, 'pt-3']}>
			<div class={about}>
				<h4 class="font-semibold">Feeds only</h4>
				<p class="mt-1 text-ink-soft">An OPML file with your feeds and folders, which other feed readers understand.</p>
			</div>
			<button class="btn" disabled={task.busy} onclick={() => task.run(async () => saveFile('dailyrill-feeds.opml', await api.exportOPML()))}>Export feeds</button>
		</div>
	</section>
</Section>
