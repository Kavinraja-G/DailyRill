<script lang="ts">
	import { onMount } from 'svelte';
	import { api } from '#lib/api.ts';
	import Section from './Section.svelte';
	import Confirm from '../Confirm.svelte';
	import { library } from '#lib/library.svelte.ts';
	import { prefs } from '#lib/session.svelte.ts';
	import { plural } from '#lib/text.ts';
	import { Task } from '#lib/task.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const task = new Task();
	const months = [0, 1, 3, 6, 12] as const;
	const after = (n: number) => `${plural(n, 'month')} after reading`;
	let chosen = $state<(typeof months)[number]>();
	const failing = $derived(library.feeds.filter((f) => f.last_error));

	onMount(() => void library.load().catch(toasts.error));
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
		<h3 class="font-semibold">Old articles</h3>
		<p id="old-articles" class="mt-1 text-ink-soft">Unread and starred articles always stay.</p>
		<label class="mt-3 block max-w-xs">
			<span class="mb-1 block">Remove read articles</span>
			<select
				class="field"
				aria-describedby="old-articles"
				value={prefs.removeAfter}
				disabled={task.busy}
				onchange={(e) => {
					const n = months[e.currentTarget.selectedIndex];
					e.currentTarget.value = String(prefs.removeAfter); // until it is confirmed and saved
					// Keeping articles longer needs no question.
					if (n && (!prefs.removeAfter || n < prefs.removeAfter)) chosen = n;
					else task.run(() => prefs.setRemoveAfter(n), 'Saved');
				}}
			>
				{#each months as n (n)}<option value={n}>{n ? after(n) : 'Never'}</option>{/each}
			</select>
		</label>
	</section>
</Section>
{#if chosen}
	<Confirm
		title="Remove read articles?"
		message="Articles you read more than {plural(chosen, 'month')} ago are removed within the hour, and others when their time comes. They cannot be brought back."
		action="Remove"
		onconfirm={() => prefs.setRemoveAfter(chosen!)}
		onclose={() => (chosen = undefined)}
	/>
{/if}
