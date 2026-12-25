import { api, type Feed, type Folder } from './api';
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

	/** Read marks and stars on their way to the server, which does not count them yet. */
	readonly saving = new Set<Promise<unknown>>();
	#changes = 0;
	#asked = 0;
	#shown = 0;

	async load() {
		for (;;) {
			await Promise.allSettled(this.saving);
			const changes = this.#changes;
			const turn = ++this.#asked;
			const [folders, feeds] = await Promise.all([api.folders(), api.feeds()]);
			if (turn < this.#shown) return; // a later answer was faster
			if (changes !== this.#changes) continue; // something was read meanwhile, so the counts may be old
			this.#shown = turn;
			this.folders = folders;
			this.feeds = feeds;
			this.loaded = true;
			return;
		}
	}

	/** Adjusts a count at once; the next load brings the server's number. */
	addUnread(feed: number, n: number) {
		this.#changes++;
		this.feeds = this.feeds.map((f) => (f.id === feed ? { ...f, unread: Math.max(0, f.unread + n) } : f));
	}

	clear() {
		this.folders = [];
		this.feeds = [];
		this.loaded = false;
	}
}
export const library = new Library();
