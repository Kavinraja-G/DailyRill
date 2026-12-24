<script lang="ts">
	let { size = 24 }: { size?: number } = $props();
</script>

<!-- A "D" with a stream running through it. The far bank takes the accent color. -->
<svg height={size} viewBox="12 8 42 48" aria-hidden="true" class="shrink-0">
	<path fill="currentColor" d="M16 8H34C34 30 22 34 22 56H16a4 4 0 0 1-4-4V12a4 4 0 0 1 4-4Z" />
	<path class="fill-water" d="M41 10.670A24 24 0 0 1 30 56H29C29 34 41 32 41 10.670Z" />
</svg>
