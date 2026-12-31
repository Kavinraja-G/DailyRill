class Toasts {
	message = $state('');
	/** Takes back what the message is about. */
	undo = $state<() => void>();
	/** True while a dialog shows the messages itself. */
	inDialog = $state(false);
	#timer = 0;

	show(message: string, undo?: () => void) {
		this.message = message;
		this.undo = undo;
		clearTimeout(this.#timer);
		this.#timer = window.setTimeout(() => (this.message = ''), undo ? 10_000 : 5000);
	}
	error = (e: unknown) => {
		this.show(e instanceof Error ? e.message : String(e));
	};
}
export const toasts = new Toasts();
