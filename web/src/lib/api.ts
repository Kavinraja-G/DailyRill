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
export type Security = S['Security'];
export type Imported = S['Imported'];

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

let onUnsure = (): Promise<void> => Promise.reject(new Error('Log in again.'));
/** fn lets the person log in again, and fails if they do not want to. */
export function whenUnsure(fn: () => Promise<void>) {
	onUnsure = fn;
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

/** For what the server only does after a login from the last minutes. */
async function sure<T>(call: () => Parameters<typeof ok<T>>[0]): Promise<T> {
	try {
		return await ok(call());
	} catch (e) {
		if ((e as ApiError).code !== 'confirm_needed') throw e;
		await onUnsure();
		return ok(call());
	}
}

const id = (id: number) => ({ params: { path: { id } } });
type Query<P extends keyof paths> = paths[P] extends { get: { parameters: { query?: infer Q } } } ? Q : never;
export type ArticleFilter = NonNullable<Query<'/articles'>>;

export const api = {
	status: () => ok(client.GET('/status')),
	setup: (username: string, password: string) => ok(client.POST('/setup', { body: { username, password } })),
	login: (username: string, password: string) => ok(client.POST('/session', { body: { username, password } })),
	logout: () => ok(client.DELETE('/session')),
	secondStep: (body: { code?: string; recovery_code?: string }) => ok(client.POST('/session/second-step', { body })),
	startPasskeyLogin: () => ok(client.POST('/session/passkey/start')),
	passkeyLogin: (credential: Record<string, unknown>) => ok(client.POST('/session/passkey', { body: credential })),
	/** With again, the provider asks who it is, even if someone is logged in there. */
	oidcURL: (again = false) => `${base()}/auth/oidc/start${again ? '?again=1' : ''}`,
	linkOIDC: async () => (await sure(() => client.POST('/me/oidc'))).url,
	me: () => ok(client.GET('/me')),
	unlinkOIDC: () => sure<void>(() => client.DELETE('/me/oidc')),
	security: () => ok(client.GET('/me/security')),
	changePassword: (new_password: string) => sure<void>(() => client.PUT('/me/password', { body: { new_password } })),
	startApp: () => sure(() => client.POST('/me/app')),
	confirmApp: async (code: string) => (await sure(() => client.POST('/me/app/confirm', { body: { code } }))).recovery_codes,
	removeApp: () => sure<void>(() => client.DELETE('/me/app')),
	newRecoveryCodes: async () => (await sure(() => client.POST('/me/recovery-codes'))).recovery_codes,
	startPasskey: () => sure(() => client.POST('/me/passkeys/start')),
	addPasskey: async (name: string, credential: Record<string, unknown>) =>
		(await sure(() => client.POST('/me/passkeys', { body: { name, credential } }))).recovery_codes,
	removePasskey: (passkey: number) => sure<void>(() => client.DELETE('/me/passkeys/{id}', id(passkey))),
	endSession: (device: number) => ok(client.DELETE('/me/sessions/{id}', id(device))),
	endOtherSessions: () => ok(client.DELETE('/me/sessions')),

	saveSettings: (changes: Partial<Settings>) => ok(client.PATCH('/me/settings', { body: changes })),

	/** For a link: browsers save an export of any size without keeping it in memory. */
	exportURL: () => base() + '/me/data',

	/** Imports an export from DailyRill or FreshRSS and reports how far it is. */
	importData: (file: Blob, onprogress: (step: 'uploading' | 'importing', percent: number) => void) =>
		new Promise<Imported>((done, fail) => {
			if (file.size > 2 ** 31)
				return fail(new ApiError('too_large', 'The file is larger than 2 GB. Whoever runs this server can import it with “dailyrill import”.'));
			const xhr = new XMLHttpRequest(); // fetch cannot say how much was sent
			let seen = 0;
			const read = () => {
				const end = xhr.responseText.lastIndexOf('\n') + 1;
				const lines = xhr.responseText.slice(seen, end).split('\n').filter(Boolean);
				seen = end;
				for (const line of lines) {
					const step: { percent?: number; done?: Imported; error?: unknown } = JSON.parse(line);
					if (step.percent !== undefined) onprogress('importing', step.percent);
					else if (step.done) done(step.done);
					else fail(toError(step, xhr.status));
				}
			};
			const lost = () =>
				fail(new ApiError('unreachable', 'The connection was lost. Import the same file again: it goes on where it stopped.'));
			xhr.open('POST', base() + '/me/data');
			xhr.withCredentials = true;
			xhr.setRequestHeader('Content-Type', 'application/octet-stream');
			xhr.upload.onprogress = (e) => onprogress('uploading', e.total && Math.floor((100 * e.loaded) / e.total));
			xhr.onprogress = () => xhr.status === 200 && read();
			xhr.onerror = lost;
			xhr.onload = () => {
				if (xhr.status === 200) {
					read();
					return lost(); // does nothing after done or fail
				}
				let body: unknown;
				try {
					body = JSON.parse(xhr.responseText);
				} catch {
					// a proxy's own page
				}
				fail(
					xhr.status === 413 && !body
						? new ApiError('too_large', 'A proxy in front of this server refuses files of this size. Its limit has to be raised.', 413)
						: toError(body, xhr.status)
				);
			};
			xhr.send(file);
		}),

	users: async () => (await ok(client.GET('/users'))).users,
	createUser: (username: string, password: string, is_admin: boolean) =>
		sure(() => client.POST('/users', { body: { username, password, is_admin } })),
	updateUser: (user: number, body: { password?: string; is_admin?: boolean; disabled?: boolean; two_factor?: false; oidc_linked?: false }) =>
		sure(() => client.PATCH('/users/{id}', { ...id(user), body })),
	deleteUser: (user: number) => sure<void>(() => client.DELETE('/users/{id}', id(user))),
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
	undoMarkRead: (changes: number[]) => ok(client.POST('/articles/mark-read/undo', { body: { changes } })),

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
