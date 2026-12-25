import { toasts } from './toast.svelte';

/**
 * Waits for a part of the app that loads on first use. If there is no
 * connection, it says so and calls undo. If the server answers but does not
 * have the file, it was updated, and app.html reloads the page.
 */
export async function lazy<T>(part: Promise<T>, undo: () => void): Promise<T | undefined> {
	try {
		return await part;
	} catch {
		const reachable = await fetch('/livez', { cache: 'no-store' }).then(
			(res) => res.ok,
			() => false
		);
		if (reachable) return;
		toasts.show('No connection to the server. Try again in a moment.');
		undo();
	}
}
