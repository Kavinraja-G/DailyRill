import { api, type Article, type ArticleFilter } from './api';
import { library } from './library.svelte';
import { plural } from './text';
import { toasts } from './toast.svelte';

const PAGE = 60;
/** The most new articles that are counted one by one. */
export const MANY = 200;

/** The list of articles on screen. */
class Stream {
	articles = $state<Article[]>([]);
	loading = $state(false);
	loaded = $state(false);
	failed = $state('');
	/** Articles that arrived after the list was loaded. */
	waiting = $state(0);
	#filter: ArticleFilter = {};
	#next = $state<string | null>(null);
	#maxID = 0;
	#request?: AbortController;
	/** Articles changed while a page is loading. The page may still show their old state. */
	#changed = new Map<number, Article>();

	get more() {
		return this.#next !== null;
	}

	async open(filter: ArticleFilter) {
		this.#filter = filter;
		this.articles = [];
		this.loaded = false;
		await this.reload();
	}

	async reload() {
		this.#next = null;
		this.waiting = 0;
		await this.#load(true);
	}

	/**
	 * Counts the articles that belong in this list but arrived after it was loaded.
	 * It asks the server instead of adding up events, which can be missed or repeated.
	 */
	async checkForNew() {
		const { articles: shown } = this;
		const page = await api.articles({ ...this.#filter, limit: MANY });
		if (shown !== this.articles) return; // another list was opened meanwhile
		const known = new Set(shown.map((a) => a.id));
		this.waiting = page.articles.filter((a) => a.id > this.#maxID && !known.has(a.id)).length;
		if (this.waiting && !shown.length) await this.reload();
	}

	async loadMore() {
		if (!this.loading && this.#next !== null) await this.#load(false);
	}

	async #load(fresh: boolean) {
		this.#request?.abort();
		const request = (this.#request = new AbortController());
		this.loading = true;
		this.#changed.clear();
		this.failed = '';
		try {
			await Promise.allSettled(library.saving); // or the list would not know of them
			const page = await api.articles(
				{ ...this.#filter, limit: PAGE, cursor: fresh ? undefined : (this.#next ?? undefined) },
				request.signal
			);
			if (this.#request !== request) return;
			for (const a of page.articles) {
				const newer = this.#changed.get(a.id);
				if (newer) [a.read, a.starred] = [newer.read, newer.starred];
			}
			if (fresh) {
				this.articles = page.articles;
				this.#maxID = page.max_id;
			} else {
				this.articles.push(...page.articles);
			}
			this.#next = page.next_cursor;
			this.loaded = true;
		} catch (e) {
			if (this.#request === request) this.failed = (e as Error).message;
		} finally {
			if (this.#request === request) this.loading = false;
		}
	}

	async #save(article: Article, changes: { read?: boolean; starred?: boolean }) {
		const saving = api.updateArticle(article.id, changes);
		library.saving.add(saving);
		try {
			await saving;
		} finally {
			library.saving.delete(saving);
		}
	}

	async setRead(article: Article, read: boolean) {
		if (article.read === read) return;
		article.read = read;
		this.#changed.set(article.id, article);
		library.addUnread(article.feed_id, read ? -1 : 1);
		try {
			await this.#save(article, { read });
		} catch (e) {
			article.read = !read;
			library.addUnread(article.feed_id, read ? 1 : -1);
			toasts.error(e);
		}
	}

	async setStarred(article: Article, starred: boolean) {
		article.starred = starred;
		this.#changed.set(article.id, article);
		try {
			await this.#save(article, { starred });
		} catch (e) {
			article.starred = !starred;
			toasts.error(e);
		}
	}

	/** Marks the whole view read, including articles further down that are not loaded yet. */
	async markAllRead() {
		const { feed_id, folder_id } = this.#filter;
		try {
			// Without any articles there is no highest id, and nothing to ask the server.
			const { marked, changes } = this.#maxID ? await api.markRead({ max_id: this.#maxID, feed_id, folder_id }) : { marked: 0, changes: [] };
			for (const a of this.articles) a.read = true;
			if (marked) toasts.show(`Marked ${plural(marked, 'article')} read`, () => this.#undoMarkRead(changes));
			else toasts.show('There is nothing to mark as read.');
			await library.load();
		} catch (e) {
			toasts.error(e);
		}
	}

	async #undoMarkRead(changes: number[]) {
		try {
			await api.undoMarkRead(changes);
			await Promise.all([this.reload(), library.load()]);
		} catch (e) {
			toasts.show((e as Error).message, () => this.#undoMarkRead(changes)); // to try again
		}
	}
}
export const stream = new Stream();
