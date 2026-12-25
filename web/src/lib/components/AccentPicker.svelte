<script lang="ts">
	import { accents, readable } from '#lib/accent.ts';
	import { prefs } from '#lib/session.svelte.ts';
	import Icon from './Icon.svelte';

	const preset = $derived(accents.find((a) => a.color === prefs.accent));
	const swatch = (color: string) => {
		const { light, dark } = readable(color);
		return `light-dark(${light}, ${dark})`;
	};
	const look =
		'relative grid size-10 sm:size-11 cursor-pointer place-items-center rounded-full text-chalk has-focus-visible:outline-2 has-focus-visible:outline-offset-4 has-focus-visible:outline-ink';
</script>

<fieldset>
	<legend class="mb-3 font-semibold">Accent color</legend>
	<div class="flex flex-wrap items-center gap-2.5 sm:gap-3">
		{#each accents as a (a.color)}
			<label class={look} style:background={swatch(a.color)} title={a.name}>
				<input type="radio" name="accent" class="sr-only" checked={preset === a} onchange={() => prefs.setAccent(a.color)} />
				<span class="sr-only">{a.name}</span>
				{#if preset === a}<Icon name="check" />{/if}
			</label>
		{/each}
		<label
			class={[look, preset && 'border-2 border-dashed border-ink-soft text-ink-soft!']}
			style:background={preset ? undefined : swatch(prefs.accent)}
			title="Choose your own"
		>
			<input type="color" class="absolute inset-0 size-full cursor-pointer opacity-0" aria-label="Choose your own" value={prefs.accent} oninput={(e) => prefs.setAccent(e.currentTarget.value)} />
			<Icon name={preset ? 'plus' : 'check'} />
		</label>
	</div>
	<p class="mt-3 text-sm text-ink-soft">
		{preset ? preset.name : 'Your own color. It is darkened or lightened where needed, so text stays readable.'}
	</p>
</fieldset>
