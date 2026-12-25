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
	function often(hours: number) {
		const [n, unit] = hours % 24 ? [hours, 'hour'] : [hours / 24, 'day'];
		return n === 1 ? `every ${unit}` : `every ${n} ${unit}s`;
	}
	const backUp = () => task.run(async () => (backups = await api.backUp()), 'Backup made and checked');
</script>

<Section title="Backups">
	{#if backups && !backups.managed}
		<p>This server keeps its data in Postgres. DailyRill does not back that up, so make sure that something else does.</p>
		<p class="text-ink-soft">Postgres has its own tool for this, <strong>pg_dump</strong>, and most hosting providers offer automatic backups.</p>
	{:else if backups}
	<section class="flex flex-wrap items-center gap-x-10 gap-y-4">
		{#if backups.every_hours}
			<p class="flex-1 basis-72 text-ink-soft">
				DailyRill makes a backup {often(backups.every_hours)}, checks it for damage, and keeps the {backups.keep === 1 ? 'latest one' : `last ${backups.keep}`}.
			</p>
		{:else}
			<div class="flex-1 basis-72">
				<p class="font-semibold">Automatic backups are off.</p>
				<p class="mt-1 text-ink-soft">Whoever runs this server turned them off with DAILYRILL_BACKUP_EVERY. Make sure that something else backs up your data.</p>
			</div>
		{/if}
		<button class="btn btn-main" disabled={task.busy} onclick={backUp}>{task.busy ? 'Backing up…' : 'Back up now'}</button>
	</section>
	{#if backups.last_error}
		<p role="alert" class="rounded-lg bg-bank p-4"><strong class="text-danger">The latest backup failed.</strong> {backups.last_error}</p>
	{/if}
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
				<p class="mt-1 text-ink-soft">None yet.{backups.every_hours ? ' The first one is made within the hour.' : ''}</p>
			{/if}
		</section>
		<section>
			<h3 class="font-semibold">Keep a copy somewhere else</h3>
			<p class="mt-1 text-ink-soft">These files are on the same disk as your articles. Copy the backups folder to another machine, so a broken disk cannot take both.</p>
		</section>
	{/if}
</Section>
