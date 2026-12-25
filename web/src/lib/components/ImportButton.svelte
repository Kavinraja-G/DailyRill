<script lang="ts">
	import { importer } from '#lib/importer.svelte.ts';

	let { onstart }: { onstart?: () => void } = $props();

	function choose(e: Event & { currentTarget: HTMLInputElement }) {
		const file = e.currentTarget.files?.[0];
		e.currentTarget.value = ''; // so that the same file can be chosen again
		if (!file) return;
		importer.start(file);
		onstart?.();
	}
</script>

<label class="btn cursor-pointer has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-water">
	Import a file<input type="file" accept=".zip,.opml,.xml,application/zip,text/xml" class="sr-only" onchange={choose} disabled={!!importer.step} />
</label>
