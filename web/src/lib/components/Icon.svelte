<script lang="ts" module>
	const paths = {
		menu: 'M4 7h16M4 12h16M4 17h10',
		plus: 'M12 5v14M5 12h14',
		back: 'M15 5l-7 7 7 7',
		close: 'M6 6l12 12M18 6L6 18',
		search: 'M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM16.2 16.2L21 21',
		refresh: 'M20 11a8 8 0 0 0-14.3-4L4 9M4 4v5h5M4 13a8 8 0 0 0 14.3 4L20 15M20 20v-5h-5',
		check: 'M4 12.5l5 5L20 6.5',
		list: 'M4 6h16M4 12h16M4 18h16',
		grid: 'M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z',
		more: 'M5 12h.01M12 12h.01M19 12h.01',
		open: 'M14 4h6v6M20 4l-9 9M10 5H5v14h14v-5',
		share: 'M12 15V3M8 7l4-4 4 4M5 12v8h14v-8',
		chevron: 'M9 6l6 6-6 6',
		star: 'M12 3.500l2.600 5.400 5.900.8-4.300 4.100 1 5.900-5.200-2.800-5.200 2.800 1-5.900L3.500 9.700l5.900-.8z',
		unread: 'M12 4c3.500 4.500 6 7 6 10.200A6 6 0 0 1 6 14.200C6 11 8.500 8.500 12 4z',
		warn: 'M12 8v5M12 16.500v.01M12 3l9.500 17h-19z',
		settings: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 4.500v5M9 14.500v5'
	};
	export type IconName = keyof typeof paths;
</script>

<script lang="ts">
	let { name, filled = false, size = 20 }: { name: IconName; filled?: boolean; size?: number } = $props();
</script>

<svg
	width={size}
	height={size}
	viewBox="0 0 24 24"
	fill={filled ? 'currentColor' : 'none'}
	stroke="currentColor"
	stroke-width={name === 'more' ? 3 : 1.8}
	stroke-linecap="round"
	stroke-linejoin="round"
	aria-hidden="true"
	class="shrink-0"><path d={paths[name]} /></svg
>
