// Gives each test a real DailyRill server with an empty data folder, and a
// local site to follow. Needs bin/dailyrill: `make e2e` builds it first.
import { test as base, expect, type Page } from '@playwright/test';
import { spawn } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';

export const USER = 'reader';
export const PASSWORD = 'a long password';

export class Site {
	url = '';
	items = Array.from({ length: 80 }, (_, i) => ({
		title: `Story ${i + 1}`,
		body: `<p>Text of story ${i + 1}.</p><script>window.hacked = true</script><img src="x" onerror="window.hacked = true">`,
		date: new Date(Date.now() - (i + 1) * 3_600_000)
	}));
	feed(name: string) {
		const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
		return `<?xml version="1.0"?><rss version="2.0"><channel><title>${name}</title><link>${this.url}</link>${this.items
			.map((i) => `<item><title>${esc(i.title)}</title><link>${this.url}/${encodeURIComponent(i.title)}</link><pubDate>${i.date.toUTCString()}</pubDate><description>${esc(i.body)}</description></item>`)
			.join('')}</channel></rss>`;
	}
}

export const test = base.extend<{ site: Site; data: string; env: Record<string, string>; server: string }>({
	env: [{}, { option: true }],
	site: async ({}, use) => {
		const site = new Site();
		const http = createServer((req, res) => {
			if (req.url === '/') {
				res.setHeader('Content-Type', 'text/html');
				res.end('<link rel="icon" href="/icon.svg"><link rel="alternate" type="application/rss+xml" title="Village News" href="/village.xml">');
			} else if (req.url === '/icon.svg') {
				res.setHeader('Content-Type', 'image/svg+xml');
				res.end('<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><rect width="32" height="32" fill="red"/></svg>');
			} else if (req.url === '/village.xml' || req.url === '/river.xml') {
				res.setHeader('Content-Type', 'application/rss+xml');
				res.end(site.feed(req.url === '/river.xml' ? 'River Watch' : 'Village News'));
			} else {
				res.statusCode = 404;
				res.end();
			}
		});
		await new Promise<void>((ok) => http.listen(0, '127.0.0.1', ok));
		site.url = `http://127.0.0.1:${(http.address() as AddressInfo).port}`;
		await use(site);
		http.closeAllConnections();
		http.close();
	},
	data: async ({}, use) => {
		const data = await mkdtemp(join(tmpdir(), 'dailyrill-e2e-'));
		await use(data);
		await rm(data, { recursive: true, force: true });
	},
	server: async ({ data, env }, use) => {
		const child = spawn('../bin/dailyrill', [], {
			env: { DAILYRILL_LISTEN: '127.0.0.1:0', DAILYRILL_DATA_DIR: data, DAILYRILL_ALLOW_PRIVATE_NETWORKS: '127.0.0.0/8', ...env }
		});
		const address = await new Promise<string>((ok, fail) => {
			let log = '';
			child.on('error', fail);
			child.on('exit', () => fail(new Error('the server stopped:\n' + log)));
			child.stderr.on('data', (chunk) => {
				log += chunk;
				const m = log.match(/address=(\S+)/);
				if (m) ok(m[1]);
			});
		});
		await use(env.DAILYRILL_BASE_URL ?? 'http://' + address);
		child.removeAllListeners('exit');
		const gone = new Promise((ok) => child.on('exit', ok));
		child.kill();
		await gone;
	},
	baseURL: async ({ server }, use) => use(server)
});

export async function setUp(page: Page) {
	await page.goto('/');
	await page.getByLabel('Username').fill(USER);
	await page.getByLabel('Password').fill(PASSWORD);
	await page.getByRole('button', { name: 'Create account' }).click();
	await expect(page.getByText('Follow your first site')).toBeVisible();
}

export async function follow(page: Page, address: string) {
	await page.getByRole('button', { name: 'Follow a site' }).first().click();
	await page.getByLabel('Website or feed address').fill(address);
	await page.getByRole('button', { name: 'Follow', exact: true }).click();
	await expect(page.getByRole('dialog')).toBeHidden();
}

/** Feeds cannot be refreshed again within a minute. This makes that minute pass. */
export function waitAMinute(data: string) {
	const db = new DatabaseSync(join(data, 'dailyrill.db'), { timeout: 5000 });
	db.exec('UPDATE feeds SET last_fetch_at = last_fetch_at - 60');
	db.close();
}

export { expect };
