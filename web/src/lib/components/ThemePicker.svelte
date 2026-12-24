<script lang="ts">
	import { prefs, type Theme } from '#lib/session.svelte.ts';

	const themes: { value: Theme; label: string; shows: ('dark' | 'light')[] }[] = [
		{ value: 'dark', label: 'Dark', shows: ['dark'] },
		{ value: 'light', label: 'Light', shows: ['light'] },
		{ value: 'system', label: 'Match my device', shows: ['dark', 'light'] }
	];
</script>

<!-- The app in miniature: feeds, the stream, and articles, in real theme colors. -->
{#snippet miniature(theme: string)}
	<svg data-theme={theme} viewBox="0 0 160 100" preserveAspectRatio="xMidYMid slice" aria-hidden="true" class="absolute inset-0 size-full">
		<rect width="160" height="100" class="fill-chalk" />
		<rect width="48" height="100" class="fill-bank" />
		<rect x="6" y="10" width="36" height="9" rx="2.5" class="fill-water-pale" />
		<g class="fill-bed">
			<rect x="10" y="27" width="24" height="3" rx="1.5" />
			<rect x="10" y="37" width="18" height="3" rx="1.5" />
			<rect x="10" y="47" width="27" height="3" rx="1.5" />
			<rect x="10" y="57" width="20" height="3" rx="1.5" />
		</g>
		<path d="M59.500 0C59.500 14 57 20 58.500 34H60C59 20 60.500 14 60.500 0Z" class="fill-bed" />
		<path d="M58.500 34C55 48 60 60 56.500 76S58 92 57 100H61.500C62.500 92 58 90 61.500 76S59 48 60 34Z" class="fill-water" />
		<circle cx="60" cy="20" r="2.600" class="fill-kingfisher" />
		<g class="fill-ink-soft">
			<rect x="70" y="12" width="60" height="4" rx="2" opacity=".5" />
			<rect x="70" y="20" width="38" height="3" rx="1.500" opacity=".35" />
		</g>
		<g class="fill-ink">
			<rect x="70" y="42" width="72" height="4.500" rx="2" />
			<rect x="70" y="50" width="48" height="3" rx="1.500" opacity=".4" />
			<rect x="70" y="72" width="56" height="4.500" rx="2" />
			<rect x="70" y="80" width="66" height="3" rx="1.500" opacity=".4" />
		</g>
	</svg>
{/snippet}

<fieldset>
	<legend class="mb-3 font-semibold">Theme</legend>
	<div class="grid grid-cols-3 gap-3 sm:gap-4">
		{#each themes as t (t.value)}
			<label class="group cursor-pointer">
				<input type="radio" name="theme" class="sr-only" checked={prefs.theme === t.value} onchange={() => prefs.setTheme(t.value)} />
				<span class="relative block aspect-[8/5] overflow-hidden rounded-lg outline-2 outline-offset-3 outline-transparent group-hover:outline-bed group-has-checked:outline-water group-has-focus-visible:outline-ink">
					{#each t.shows as theme, i (theme)}
						<span class="absolute inset-0" style:clip-path={i ? 'polygon(100% 0, 100% 100%, 0 100%)' : undefined}>{@render miniature(theme)}</span>
					{/each}
				</span>
				<span class="mt-2.5 block text-sm text-ink-soft group-has-checked:font-semibold group-has-checked:text-ink">{t.label}</span>
			</label>
		{/each}
	</div>
</fieldset>
