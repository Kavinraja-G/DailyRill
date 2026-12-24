import { applyAccent, savedAccent } from './accent';
import { api, type Status, type User } from './api';
import { storage } from './platform';

export type Theme = 'system' | 'light' | 'dark';
export type View = 'list' | 'grid';

class Session {
	status = $state<Status>();
	user = $state<User | null>(null);
}
export const session = new Session();

export async function loadSession() {
	const status = await api.status();
	if (!status.setup_required) {
		session.user = await api.me().catch((e) => {
			if (e.code === 'logged_out') return null;
			throw e;
		});
	}
	// Last, because the layout redirects as soon as it is known.
	session.status = status;
}

const oneOf = <T extends string>(value: string | null, options: readonly T[]): T =>
	options.find((o) => o === value) ?? options[0];

class Preferences {
	theme = $state<Theme>(oneOf(storage.get('theme'), ['dark', 'light', 'system']));
	accent = $state(savedAccent());
	view = $state<View>(oneOf(storage.get('view'), ['list', 'grid']));
	unreadOnly = $state(storage.get('unread') !== 'false');
	#closed = $state<number[]>(JSON.parse(storage.get('closed') ?? '[]'));

	setTheme(theme: Theme) {
		this.theme = theme;
		storage.set('theme', theme);
	}
	setAccent(color: string) {
		this.accent = color;
		applyAccent(color);
	}
	setView(view: View) {
		this.view = view;
		storage.set('view', view);
	}
	setUnreadOnly(on: boolean) {
		this.unreadOnly = on;
		storage.set('unread', String(on));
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
