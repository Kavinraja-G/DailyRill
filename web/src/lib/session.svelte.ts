import { applyAccent, savedAccent } from './accent';
import { api, type Me, type Settings, type Status } from './api';
import { storage } from './platform';
import { toasts } from './toast.svelte';

export type Theme = Settings['theme'];
export type View = Settings['view'];
export type Typeface = Settings['typeface'];
export type Width = Settings['text_width'];

/** Article text sizes in rem. */
const sizes = [1, 1.125, 1.25, 1.4, 1.6];
const widths: Record<Width, number> = { narrow: 34, medium: 42, wide: 54 };

class Session {
	status = $state<Status>();
	user = $state<Me | null>(null);
}
export const session = new Session();

/** Call this with every fresh copy of the user, so that their settings apply. */
export function signIn(user: Me) {
	prefs.adopt(user);
	session.user = user;
}

export async function loadSession() {
	const status = await api.status();
	if (!status.setup_required) {
		const user = await api.me().catch((e) => {
			if (e.code === 'logged_out') return null;
			throw e;
		});
		if (user) signIn(user);
		else session.user = null;
	}
	// Last, because the layout redirects as soon as it is known.
	session.status = status;
}

const oneOf = <T extends string>(value: string | null, options: readonly T[]): T =>
	options.find((o) => o === value) ?? options[0];

function parsed<T>(key: string, otherwise: T): T {
	try {
		return JSON.parse(storage.get(key) ?? 'null') ?? otherwise;
	} catch {
		return otherwise;
	}
}

/**
 * What people chose. It belongs to the account; this browser keeps a copy, so
 * that the page starts in the right colors. Which folders are closed is only
 * remembered here.
 */
class Preferences {
	theme = $state<Theme>(oneOf(storage.get('theme'), ['dark', 'light', 'system']));
	accent = $state(savedAccent());
	view = $state<View>(oneOf(storage.get('view'), ['list', 'grid']));
	typeface = $state<Typeface>(oneOf(storage.get('typeface'), ['serif', 'sans']));
	width = $state<Width>(oneOf(storage.get('width'), ['medium', 'narrow', 'wide']));
	#size = $state(sizes.indexOf(Number(storage.get('size') ?? 1.125)));
	unreadOnly = $state(storage.get('unread') !== 'false');
	/** Read articles are removed after this many months; 0 keeps them. */
	removeAfter = $state<Settings['remove_after_months']>(0);
	#closed = $state<number[]>(parsed('closed', []));
	#timer = 0;

	/** Takes over the account's settings, except what was changed here and is not saved yet. */
	adopt(user: Me) {
		const waiting = this.#waiting(user.id);
		this.#apply({ ...user.settings, ...waiting });
		if (Object.keys(waiting).length) this.#saveSoon(user.id);
		else storage.set('unsaved', '');
	}
	#apply(s: Partial<Settings>) {
		if (s.theme) storage.set('theme', (this.theme = s.theme));
		if (s.accent) applyAccent((this.accent = s.accent));
		if (s.view) storage.set('view', (this.view = s.view));
		if (s.typeface) storage.set('typeface', (this.typeface = s.typeface));
		if (s.text_width) storage.set('width', (this.width = s.text_width));
		if (s.text_size) {
			this.#size = sizes.indexOf(s.text_size);
			storage.set('size', String(s.text_size));
		}
		if (s.unread_only !== undefined) storage.set('unread', String((this.unreadOnly = s.unread_only)));
		if (s.remove_after_months !== undefined) this.removeAfter = s.remove_after_months;
	}
	/** Changes that have not reached the server, kept in the browser in case it closes or is offline. */
	#waiting(user: number): Partial<Settings> {
		const w = parsed<{ user?: number; changes?: Partial<Settings> }>('unsaved', {});
		return (w.user === user && w.changes) || {};
	}
	#change(changes: Partial<Settings>) {
		this.#apply(changes);
		const user = session.user?.id;
		if (user === undefined) return;
		storage.set('unsaved', JSON.stringify({ user, changes: { ...this.#waiting(user), ...changes } }));
		this.#saveSoon(user);
	}
	/** Waits a little, because picking a color sends dozens of changes. */
	#saveSoon(user: number) {
		clearTimeout(this.#timer);
		this.#timer = window.setTimeout(async () => {
			const sent = this.#waiting(user);
			if (session.user?.id !== user || !Object.keys(sent).length) return;
			try {
				await api.saveSettings(sent);
			} catch (e) {
				// Without a connection it is sent with the next change or visit.
				if ((e as { code?: string }).code !== 'bad_settings') return;
				toasts.error(e);
			}
			const newer = Object.entries(this.#waiting(user)).filter(([k, v]) => sent[k as keyof Settings] !== v);
			storage.set('unsaved', newer.length ? JSON.stringify({ user, changes: Object.fromEntries(newer) }) : '');
		}, 400);
	}

	setTheme(theme: Theme) {
		this.#change({ theme });
	}
	setAccent(accent: string) {
		this.#change({ accent });
	}
	/** Custom properties for `.prose` and the column around it. */
	articleStyle = $derived(
		`--article-size: ${this.#sizeRem()}rem; --article-font: var(--font-${this.typeface}); --article-width: ${widths[this.width]}rem`
	);
	#sizeRem() {
		return sizes[this.#size] ?? 1.125;
	}
	canResize(by: 1 | -1) {
		return sizes[this.#sizeIndex() + by] !== undefined;
	}
	#sizeIndex() {
		return sizes.indexOf(this.#sizeRem());
	}
	resize(by: 1 | -1) {
		if (this.canResize(by)) this.#change({ text_size: sizes[this.#sizeIndex() + by] });
	}
	setTypeface(typeface: Typeface) {
		this.#change({ typeface });
	}
	setWidth(text_width: Width) {
		this.#change({ text_width });
	}
	setView(view: View) {
		this.#change({ view });
	}
	setUnreadOnly(unread_only: boolean) {
		this.#change({ unread_only });
	}
	/** Saved at once and not kept for later, because it deletes things. */
	async setRemoveAfter(remove_after_months: Settings['remove_after_months']) {
		await api.saveSettings({ remove_after_months });
		this.removeAfter = remove_after_months;
	}
	isOpen(folder: number) {
		return !this.#closed.includes(folder);
	}
	toggleFolder(folder: number) {
		this.#closed = this.isOpen(folder) ? [...this.#closed, folder] : this.#closed.filter((f) => f !== folder);
		storage.set('closed', JSON.stringify(this.#closed));
	}
}
export const prefs = new Preferences();
