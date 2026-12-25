// The only module that talks to the server. Types come from api/openapi.yaml;
// run `npm run api` after changing it.
import createClient from 'openapi-fetch';
import type { components, paths } from './api-types';
import { serverURL } from './platform';

type S = components['schemas'];
export type User = S['User'];
export type Me = S['Me'];
export type Settings = S['Settings'];
export type Status = S['Status'];
export type Folder = S['Folder'];
export type Feed = S['Feed'];
export type Article = S['Article'];
export type ArticleDetail = S['ArticleDetail'];
export type Backups = S['Backups'];

export class ApiError extends Error {
	constructor(
		readonly code: string,
		message: string,
		readonly status = 0
	) {
		super(message);
	}
}

const base = () => serverURL() + '/api/v1';
const client = createClient<paths>({ baseUrl: base(), credentials: 'include' });

let onLoggedOut = () => {};
export function whenLoggedOut(fn: () => void) {
	onLoggedOut = fn;
}

const unreachable = () =>
	new ApiError('unreachable', 'The server cannot be reached. Check your connection and try again.');

function toError(body: unknown, status: number): ApiError {
	const e = (body as S['Error'] | undefined)?.error;
	const err = new ApiError(e?.code ?? 'unknown', e?.message ?? `The server answered ${status}.`, status);
	if (err.code === 'logged_out') onLoggedOut();
	return err;
}

async function ok<T>(call: Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
	const res = await call.catch(() => {
		throw unreachable();
	});
	if (!res.response.ok) throw toError(res.error, res.response.status);
	return res.data as T;
}

const id = (id: number) => ({ params: { path: { id } } });
type Query<P extends keyof paths> = paths[P] extends { get: { parameters: { query?: infer Q } } } ? Q : never;
export type ArticleFilter = NonNullable<Query<'/articles'>>;

export const api = {
	status: () => ok(client.GET('/status')),
	setup: (username: string, password: string) => ok(client.POST('/setup', { body: { username, password } })),
	login: (username: string, password: string) => ok(client.POST('/session', { body: { username, password } })),
	logout: () => ok(client.DELETE('/session')),
	oidcURL: (link = false) => `${base()}/auth/oidc/start${link ? '?link=1' : ''}`,
	me: () => ok(client.GET('/me')),
	changePassword: (new_password: string, current_password?: string) =>
		ok(client.PUT('/me/password', { body: { new_password, current_password } })),

	saveSettings: (changes: Partial<Settings>) => ok(client.PATCH('/me/settings', { body: changes })),

	users: async () => (await ok(client.GET('/users'))).users,
	createUser: (username: string, password: string, is_admin: boolean) =>
		ok(client.POST('/users', { body: { username, password, is_admin } })),
	updateUser: (user: number, body: { password?: string; is_admin?: boolean; disabled?: boolean }) =>
		ok(client.PATCH('/users/{id}', { ...id(user), body })),
	deleteUser: (user: number) => ok(client.DELETE('/users/{id}', id(user))),
	backups: () => ok(client.GET('/admin/backups')),
	backUp: () => ok(client.POST('/admin/backups')),

	folders: async () => (await ok(client.GET('/folders'))).folders,
	createFolder: (name: string, parent_id: number | null = null) =>
		ok(client.POST('/folders', { body: { name, parent_id } })),
	updateFolder: (folder: number, body: { name?: string; parent_id?: number | null }) =>
		ok(client.PATCH('/folders/{id}', { ...id(folder), body })),
	deleteFolder: (folder: number) => ok(client.DELETE('/folders/{id}', id(folder))),

	feeds: async () => (await ok(client.GET('/feeds'))).feeds,
	discover: async (url: string) => (await ok(client.POST('/feeds/discover', { body: { url } }))).candidates,
	follow: (url: string, folder_id: number | null) => ok(client.POST('/feeds', { body: { url, folder_id } })),
	updateFeed: (feed: number, body: { title?: string; folder_id?: number | null }) =>
		ok(client.PATCH('/feeds/{id}', { ...id(feed), body })),
	unfollow: (feed: number) => ok(client.DELETE('/feeds/{id}', id(feed))),
	refresh: (feed?: number) =>
		feed ? ok(client.POST('/feeds/{id}/refresh', id(feed))) : ok(client.POST('/feeds/refresh')),

	iconURL: (feed: Feed) => `${base()}/feeds/${feed.id}/icon?v=${feed.icon}`,

	articles: (query: ArticleFilter, signal?: AbortSignal) =>
		ok(client.GET('/articles', { params: { query }, signal })),
	article: (article: number) => ok(client.GET('/articles/{id}', id(article))),
	updateArticle: (article: number, body: { read?: boolean; starred?: boolean }) =>
		ok(client.PATCH('/articles/{id}', { ...id(article), body })),
	markRead: (body: { max_id: number; feed_id?: number; folder_id?: number }) =>
		ok(client.POST('/articles/mark-read', { body })),

	async exportOPML(): Promise<Blob> {
		const res = await fetch(base() + '/opml', { credentials: 'include' }).catch(() => {
			throw unreachable();
		});
		if (!res.ok) throw toError(await res.json().catch(() => undefined), res.status);
		return res.blob();
	},
	async importOPML(file: Blob): Promise<{ added: number; skipped: number }> {
		const res = await fetch(base() + '/opml', {
			method: 'POST',
			credentials: 'include',
			headers: { 'Content-Type': 'text/x-opml' },
			body: file
		}).catch(() => {
			throw unreachable();
		});
		const body = await res.json().catch(() => undefined);
		if (!res.ok) throw toError(body, res.status);
		return body;
	},

	/**
	 * Calls back whenever there may be something new: after a feed was refreshed,
	 * and after every (re)connect, because events in between were missed. Many
	 * feeds finish close together, so it waits a moment and calls back once.
	 *
	 * Hidden tabs let go of their connection: browsers allow about six per server,
	 * so a few forgotten tabs would otherwise block all others. Browsers reconnect
	 * by themselves, but not after an error page, which is what a proxy sends while
	 * the server restarts. That case is handled here.
	 */
	onNews(fn: () => void): () => void {
		let source: EventSource | undefined;
		let retry = 0;
		let soon = 0;
		const news = () => {
			clearTimeout(soon);
			soon = window.setTimeout(fn, 400);
		};
		const connect = () => {
			const s = (source = new EventSource(base() + '/events', { withCredentials: true }));
			s.addEventListener('open', news);
			s.addEventListener('feed.updated', news);
			s.addEventListener('error', () => {
				if (s.readyState === EventSource.CLOSED && s === source) retry = window.setTimeout(connect, 10_000);
			});
		};
		const disconnect = () => {
			clearTimeout(retry);
			clearTimeout(soon); // connecting again brings the next one
			source?.close();
			source = undefined;
		};
		const onvisibility = () => {
			if (document.hidden) disconnect();
			else if (!source) connect();
		};
		onvisibility();
		document.addEventListener('visibilitychange', onvisibility);
		return () => {
			document.removeEventListener('visibilitychange', onvisibility);
			disconnect();
		};
	}
};
