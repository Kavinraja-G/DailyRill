import { toasts } from './toast.svelte';

/** Runs one server action at a time and reports how it went. */
export class Task {
	busy = $state(false);

	async run(work: () => Promise<unknown>, done?: string): Promise<boolean> {
		this.busy = true;
		try {
			await work();
			if (done) toasts.show(done);
			return true;
		} catch (e) {
			toasts.error(e);
			return false;
		} finally {
			this.busy = false;
		}
	}
}
