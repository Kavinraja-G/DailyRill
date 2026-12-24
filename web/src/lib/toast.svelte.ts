class Toasts {
	message = $state('');
	#timer = 0;

	show(message: string) {
		this.message = message;
		clearTimeout(this.#timer);
		this.#timer = window.setTimeout(() => (this.message = ''), 5000);
	}
	error = (e: unknown) => {
		this.show(e instanceof Error ? e.message : String(e));
	};
}
export const toasts = new Toasts();
