<script lang="ts">
	import Modal from './Modal.svelte';

	let {
		title,
		message,
		action,
		onconfirm,
		onclose
	}: { title: string; message: string; action: string; onconfirm: () => Promise<void>; onclose: () => void } = $props();
	let error = $state('');

	async function confirm() {
		try {
			await onconfirm();
			onclose();
		} catch (e) {
			error = (e as Error).message;
		}
	}
</script>

<Modal {title} {onclose}>
	<p>{message}</p>
	{#if error}<p role="alert" class="mt-3 text-danger">{error}</p>{/if}
	<div class="mt-6 flex justify-end gap-2">
		<button class="btn" onclick={onclose}>Cancel</button>
		<button class="btn btn-danger" onclick={confirm}>{action}</button>
	</div>
</Modal>
