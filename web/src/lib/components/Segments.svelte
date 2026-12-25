<script lang="ts" generics="T extends string">
	import Icon, { type IconName } from './Icon.svelte';

	let {
		label,
		options,
		value,
		onchange
	}: {
		label: string;
		options: { value: T; label: string; icon?: IconName }[];
		value: T;
		onchange: (value: T) => void;
	} = $props();
	const name = $props.id();
</script>

<!-- Radio buttons, so arrow keys and screen readers work as people expect. -->
<fieldset class="flex rounded-lg bg-bank p-0.5">
	<legend class="sr-only">{label}</legend>
	{#each options as o (o.value)}
		<label
			title={o.icon && o.label}
			class="flex min-h-8 flex-1 cursor-pointer items-center justify-center rounded-md px-3 text-sm font-semibold text-ink-soft hover:text-ink has-checked:bg-bank-deep has-checked:text-ink has-focus-visible:outline-2 has-focus-visible:outline-water"
		>
			<input type="radio" {name} class="sr-only" checked={value === o.value} onchange={() => onchange(o.value)} />
			{#if o.icon}<Icon name={o.icon} size={18} /><span class="sr-only">{o.label}</span>{:else}{o.label}{/if}
		</label>
	{/each}
</fieldset>
