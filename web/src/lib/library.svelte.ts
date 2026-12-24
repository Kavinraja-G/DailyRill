import { api, type Feed, type Folder } from './api';
import { plural } from './text';
import { toasts } from './toast.svelte';
import { buildTree } from './tree';

/** The user's folders and feeds with their unread counts. */
class Library {
	folders = $state.raw<Folder[]>([]);
	feeds = $state.raw<Feed[]>([]);
	loaded = $state(false);
	tree = $derived(buildTree(this.folders, this.feeds));
	#byId = $derived(new Map(this.feeds.map((f) => [f.id, f])));

	feed = (id: number) => this.#byId.get(id);
	folder = (id: number) => this.folders.find((f) => f.id === id);

	/** Whether a feed is in a folder or one of its subfolders. */
	isInside(feed: number, folder: number): boolean {
		let at = this.feed(feed)?.folder_id ?? null;
		while (at !== null && at !== folder) at = this.folder(at)?.parent_id ?? null;
		return at === folder;
	}

	async load() {
		const [folders, feeds] = await Promise.all([api.folders(), api.feeds()]);
		this.folders = folders;
		this.feeds = feeds;
		this.loaded = true;
	}

	/** Imports the OPML file chosen in a file input and says what happened. */
	async importFrom(input: HTMLInputElement) {
		const file = input.files?.[0];
		if (!file) return;
		input.value = ''; // so that the same file can be chosen again
		const { added, skipped } = await api.importOPML(file);
		toasts.show(`Added ${plural(added, 'feed')}` + (skipped ? `, skipped ${skipped} that you already follow or that cannot be loaded` : ''));
		await this.load();
	}

	/** Adjusts a count at once; the next load brings the server's number. */
	addUnread(feed: number, n: number) {
		this.feeds = this.feeds.map((f) => (f.id === feed ? { ...f, unread: Math.max(0, f.unread + n) } : f));
	}

	clear() {
		this.folders = [];
		this.feeds = [];
		this.loaded = false;
	}
}
export const library = new Library();
