<script lang="ts">
	import { prefs } from '#lib/session.svelte.ts';
	import AccentPicker from '../AccentPicker.svelte';
	import Section from './Section.svelte';
	import TextControls from '../TextControls.svelte';
	import ThemePicker from '../ThemePicker.svelte';
</script>

<Section title="Appearance">
	<p class="text-ink-soft">Changes apply at once and are saved with your account.</p>
	<ThemePicker />
	<AccentPicker />
	<section>
		<h3 class="mb-3 font-semibold">Article text</h3>
		<div class="max-w-md"><TextControls /></div>
		<div class="mt-5 overflow-hidden rounded-lg border border-bank-deep px-5 py-6" style={prefs.articleStyle}>
			<div class="prose mx-auto max-w-(--article-width)">
				<p>
					The river froze on a Tuesday, which was inconvenient, because the count was on Wednesday. Eleven volunteers came anyway, with flasks and
					<span class="text-water underline decoration-1 underline-offset-[0.18em]">borrowed binoculars</span>, and spread out along four miles of bank.
				</p>
			</div>
		</div>
	</section>
</Section>
