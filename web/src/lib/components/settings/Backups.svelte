<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type Backups } from '#lib/api.ts';
	import Section from './Section.svelte';
	import { Task } from '#lib/task.svelte.ts';
	import { longTime } from '#lib/time.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const task = new Task();
	let backups = $state<Backups>();
	onMount(() => void api.backups().then((b) => (backups = b), toasts.error));

	const size = (n: number) => (n < 1e6 ? `${Math.ceil(n / 1e3)} KB` : `${(n / 1e6).toFixed(1)} MB`);
	const backUp = () => task.run(async () => (backups = await api.backUp()), 'Backup made and checked');
</script>

<Section title="Backups">
	{#if backups && !backups.managed}
		<p>This server keeps its data in Postgres. DailyRill does not back that up, so make sure that something else does.</p>
		<p class="text-ink-soft">Postgres has its own tool for this, <strong>pg_dump</strong>, and most hosting providers offer automatic backups.</p>
	{:else}
	<section class="flex flex-wrap items-center gap-x-10 gap-y-4">
		<p class="flex-1 basis-72 text-ink-soft">DailyRill makes a backup every day, checks it for damage, and keeps the last 7.</p>
		<button class="btn btn-main" disabled={task.busy} onclick={backUp}>{task.busy ? 'Backing up…' : 'Back up now'}</button>
	</section>
	{#if backups?.last_error}
		<p role="alert" class="rounded-lg bg-bank p-4"><strong class="text-danger">The latest backup failed.</strong> {backups.last_error}</p>
	{/if}
	{#if backups}
		<section>
			<h3 class="font-semibold">On this server</h3>
			{#if backups.backups.length}
				<ul class="mt-2 divide-y divide-bank-deep">
					{#each backups.backups as b (b.name)}
						<li class="flex min-h-12 items-center justify-between gap-4">
							<span title={b.name}>{longTime(b.created_at)}{#if b.name.startsWith('before-upgrade')}<span class="text-ink-soft">, before an upgrade</span>{/if}</span>
							<span class="shrink-0 text-sm text-ink-soft tabular-nums">{size(b.size)}</span>
						</li>
					{/each}
				</ul>
			{:else}
				<p class="mt-1 text-ink-soft">None yet. The first one is made within a day.</p>
			{/if}
		</section>
		<section>
			<h3 class="font-semibold">Keep a copy somewhere else</h3>
			<p class="mt-1 text-ink-soft">These files are on the same disk as your articles. Copy the backups folder to another machine, so a broken disk cannot take both.</p>
		</section>
	{/if}
	{/if}
</Section>
