<script lang="ts">
	import { prefs } from '#lib/session.svelte.ts';
	import Segments from './Segments.svelte';
</script>

<div class="grid grid-cols-[auto_minmax(0,15rem)] items-center justify-between gap-x-8 gap-y-3">
	<span>Text size</span>
	<div class="flex rounded-lg bg-bank p-0.5">
		<button class="grid h-8 flex-1 place-items-center rounded-md text-sm font-bold hover:bg-bank-deep disabled:opacity-35" aria-label="Smaller text" disabled={!prefs.canResize(-1)} onclick={() => prefs.resize(-1)}>A</button>
		<button class="grid h-8 flex-1 place-items-center rounded-md text-xl leading-none font-bold hover:bg-bank-deep disabled:opacity-35" aria-label="Larger text" disabled={!prefs.canResize(1)} onclick={() => prefs.resize(1)}>A</button>
	</div>
	<span>Column</span>
	<Segments
		label="Column width"
		options={[
			{ value: 'narrow', label: 'Narrow' },
			{ value: 'medium', label: 'Medium' },
			{ value: 'wide', label: 'Wide' }
		]}
		value={prefs.width}
		onchange={(v) => prefs.setWidth(v)}
	/>
	<span>Typeface</span>
	<Segments
		label="Typeface"
		options={[
			{ value: 'serif', label: 'Literata' },
			{ value: 'sans', label: 'Schibsted' }
		]}
		value={prefs.typeface}
		onchange={(v) => prefs.setTypeface(v)}
	/>
</div>
