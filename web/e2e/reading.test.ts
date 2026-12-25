import { DatabaseSync } from 'node:sqlite';
import { expect, follow, PASSWORD, setUp, test, USER, waitAMinute } from './server';

const story = (n: number) => new RegExp(`Story ${n}(?!\\d)`);

test('set up, follow, read, star, search and mark all read', async ({ page, site }) => {
	const problems: string[] = [];
	page.on('console', (m) => /Content Security Policy/i.test(m.text()) && problems.push(m.text()));
	page.on('pageerror', (e) => problems.push(e.message));
	await setUp(page);
	await follow(page, site.url);
	const feeds = page.getByRole('navigation', { name: 'Feeds' });
	const list = page.getByRole('main');
	await expect(feeds.getByRole('link', { name: /Village News/ })).toContainText('80');

	await list.getByRole('link', { name: story(1) }).click();
	await expect(page.getByRole('article')).toContainText('Text of story 1.');
	await expect(feeds.getByRole('link', { name: /Village News/ })).toContainText('79');
	expect(await page.evaluate(() => 'hacked' in window)).toBe(false);

	await page.keyboard.press('j');
	await expect(page.getByRole('article')).toContainText('Text of story 2.');
	await page.keyboard.press('s');
	await expect(page.getByRole('button', { name: 'Star' })).toHaveAttribute('aria-pressed', 'true');
	await page.goBack();
	await expect(page.getByRole('article')).toBeHidden();

	await feeds.getByRole('link', { name: 'Starred' }).click();
	await expect(list.getByRole('link', { name: story(2) })).toBeVisible();
	await expect(list.getByRole('link', { name: /Story/ })).toHaveCount(1);

	await page.keyboard.press('/');
	await page.getByLabel('Search articles').fill('"story 77');
	await page.keyboard.press('Enter');
	await expect(list.getByRole('link', { name: story(77) })).toBeVisible();

	// Includes articles that were never scrolled into view.
	await feeds.getByRole('link', { name: 'All articles' }).click();
	await page.getByRole('button', { name: 'Mark all read' }).click();
	await expect(page.getByText('Marked 78 articles read')).toBeVisible();
	await page.reload();
	await expect(page.getByText("You've read everything here.")).toBeVisible();
	expect(problems).toEqual([]);
});

test('the list loads more on scroll and keeps few elements on the page', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	const list = page.getByRole('main');
	await expect(list.getByRole('link', { name: story(1) })).toBeVisible();
	await list.getByRole('link', { name: story(1) }).hover();
	await expect(async () => {
		await page.mouse.wheel(0, 3000);
		await expect(list.getByRole('link', { name: story(80) })).toBeVisible({ timeout: 300 });
	}).toPass();
	expect(await list.getByRole('link').count()).toBeLessThan(40);
});

test('new articles are announced without moving the list', async ({ page, site, data }) => {
	await setUp(page);
	await follow(page, site.url);
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
	site.items.unshift({ title: 'Flood warning', body: '<p>Water rises.</p>', date: new Date() });
	waitAMinute(data);
	await page.keyboard.press('r');
	await page.getByRole('button', { name: 'Show 1 new article' }).click();
	await expect(page.getByRole('main').getByRole('link', { name: /Flood warning/ })).toBeVisible();
});

test('folders, feed menu, and moving feeds by OPML', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url + '/river.xml');
	const feeds = page.getByRole('navigation', { name: 'Feeds' });
	await page.getByRole('button', { name: 'New folder' }).click();
	await page.getByLabel('Name').fill('Local');
	await page.getByRole('button', { name: 'Create folder' }).click();
	await feeds.getByRole('listitem').filter({ hasText: 'River Watch' }).hover();
	await page.getByRole('button', { name: 'Options for River Watch' }).click();
	await page.getByRole('menuitem', { name: 'Edit' }).click();
	await page.getByLabel('Name').fill('The river');
	await page.getByLabel('Folder').selectOption({ label: 'Local' });
	await page.getByRole('button', { name: 'Save changes' }).click();
	await expect(feeds.getByRole('link', { name: /Local/ })).toContainText('80');
	await feeds.getByRole('button', { name: 'Close Local' }).click();
	await expect(feeds.getByRole('link', { name: /The river/ })).toBeHidden();
	await feeds.getByRole('button', { name: 'Open Local' }).click();

	await page.goto('/?settings=import-export');
	const download = page.waitForEvent('download');
	await page.getByRole('button', { name: 'Export feeds' }).click();
	const file = await (await download).path();
	await page.goto('/');
	await feeds.getByRole('listitem').filter({ hasText: 'The river' }).last().hover();
	await page.getByRole('button', { name: 'Options for The river' }).click();
	await page.getByRole('menuitem', { name: 'Unfollow' }).click();
	await page.getByRole('button', { name: 'Unfollow' }).click();
	await expect(feeds.getByRole('link', { name: /The river/ })).toBeHidden();

	await page.getByLabel('Import a file').setInputFiles(file); // offered to everyone without feeds
	await expect(page.getByRole('dialog').getByText('Added 1 feed.')).toBeVisible();
	await page.goto('/');
	await expect(feeds.getByRole('link', { name: /The river/ })).toContainText('80');
});

test('an admin adds someone, who sees only their own feeds', async ({ page, site, browser, server }) => {
	await setUp(page);
	await follow(page, site.url);
	await page.goto('/?settings=');
	const settings = page.getByRole('navigation', { name: 'Settings' });
	await settings.getByRole('link', { name: 'People' }).click();
	await page.getByRole('button', { name: 'Add someone' }).click();
	await page.getByLabel('Username').fill('guest');
	await page.getByRole('dialog', { name: 'Add someone' }).getByLabel('Password').fill('first long password');
	await page.getByRole('button', { name: 'Create account' }).click();
	await expect(page.getByText('Created guest')).toBeVisible();
	await page.getByRole('button', { name: 'Options for guest' }).click();
	await page.getByRole('menuitem', { name: 'Set new password' }).click();
	await page.getByRole('dialog', { name: 'New password for guest' }).getByLabel('Password').fill('another password');
	await page.getByRole('button', { name: 'Set password' }).click();
	await expect(page.getByText('Password set.')).toBeVisible();
	await settings.getByRole('link', { name: 'Backups' }).click();
	await page.getByRole('button', { name: 'Back up now' }).click();
	await expect(page.getByText('Backup made and checked')).toBeVisible();

	const other = await (await browser.newContext({ baseURL: server })).newPage();
	await other.goto('/?settings=');
	await expect(other).toHaveURL(/\/login$/);
	await other.getByLabel('Username').fill('guest');
	await other.getByLabel('Password').fill('wrong password');
	await other.getByRole('button', { name: 'Log in' }).click();
	await expect(other.getByRole('alert')).toContainText('wrong');
	await other.getByLabel('Password').fill('another password');
	await other.getByRole('button', { name: 'Log in' }).click();
	await expect(other.getByText('Follow your first site')).toBeVisible();
	await other.goto('/?settings=');
	await expect(other.getByRole('link', { name: 'People' })).toHaveCount(0);

	await settings.getByRole('link', { name: 'Account' }).click();
	await page.getByRole('button', { name: 'Log out' }).click();
	await expect(page).toHaveURL(/\/login$/);
	await page.getByLabel('Username').fill(USER);
	await page.getByLabel('Password').fill(PASSWORD);
	await page.getByRole('button', { name: 'Log in' }).click();
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
});

test('works on a phone, and the app opens without a network', async ({ page, site, context }) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await setUp(page);
	await follow(page, site.url);
	await page.getByRole('main').getByRole('link', { name: story(1) }).click();
	await expect(page.getByRole('main')).toBeHidden();
	await page.getByRole('button', { name: 'Close article' }).click();
	await page.getByRole('button', { name: 'Show feeds' }).click();
	await page.getByRole('navigation', { name: 'Feeds' }).getByRole('link', { name: 'Starred' }).click();
	await expect(page.getByText('Nothing starred yet.')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);

	await page.evaluate(() => navigator.serviceWorker.ready);
	await context.setOffline(true);
	await page.reload();
	await expect(page.getByText('The server cannot be reached.')).toBeVisible();
});

test('the accent color is remembered, adjusted per theme, and can be reset', async ({ page }) => {
	await setUp(page);
	await page.goto('/?settings=');
	const water = () => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--water').trim());
	await expect(page.getByRole('radio', { name: 'Dark' })).toBeChecked();
	await page.getByText('Light', { exact: true }).click();
	const original = await water();
	await page.getByTitle('Violet').click();
	expect(await water()).toBe('#7447c7');
	// Visible right here, not only on the next page.
	await expect(page.locator('svg[data-theme=light] .fill-water').first()).toHaveCSS('fill', 'rgb(116, 71, 199)');
	await page.getByText('Dark', { exact: true }).click();
	const dark = await water();
	expect(dark).not.toBe('#7447c7');
	await page.getByLabel('Choose your own').fill('#ffee00');
	await page.getByText('Light', { exact: true }).click();
	const custom = await water();
	await page.reload();
	await expect(page.getByLabel('Choose your own')).toHaveValue('#ffee00');
	expect(await water()).toBe(custom);
	await page.getByTitle('River').click();
	await page.reload();
	await expect(page.getByRole('radio', { name: 'River' })).toBeChecked();
	expect(await water()).toBe(original);
});

test('article text can be adjusted while reading, and stays that way', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	await page.getByRole('main').getByRole('link', { name: story(1) }).click();
	const text = page.locator('.prose');
	await expect(text).toHaveCSS('font-size', '18px');
	await page.getByRole('button', { name: 'Text options' }).click();
	await page.getByRole('button', { name: 'Larger text' }).click();
	await page.getByText('Schibsted').click();
	await expect(text).toHaveCSS('font-size', '20px');
	await expect(text).toHaveCSS('font-family', /Schibsted/);
	// Escape closes the panel first, then the article.
	await page.keyboard.press('Escape');
	await expect(page.getByRole('button', { name: 'Larger text' })).toBeHidden();
	await expect(page.getByRole('article')).toBeVisible();
	await page.getByRole('button', { name: 'Next article' }).click();
	await expect(page.getByRole('article')).toContainText('Text of story 2.');
	await page.reload();
	await expect(text).toHaveCSS('font-size', '20px');
});

test('settings on a phone open one section at a time', async ({ page }) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await setUp(page);
	await page.goto('/?settings=');
	await expect(page.getByRole('heading', { name: 'Appearance' })).toBeHidden();
	for (const name of ['Appearance', 'Feeds', 'Import & export', 'Account', 'Security', 'People', 'Backups', 'Keyboard shortcuts']) {
		await page.getByRole('link', { name }).click();
		await expect(page.getByRole('heading', { name, level: 2 })).toBeVisible();
		expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
		await page.getByRole('link', { name: 'Back to settings' }).click();
	}
});

test('an article opened by its address is marked read, even if the list loads later', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	const href = await page.getByRole('main').getByRole('link', { name: story(3) }).getAttribute('href');
	await page.route('**/api/v1/articles?*', async (route) => {
		const response = await route.fetch(); // answered before the article is marked read
		await new Promise((ok) => setTimeout(ok, 500));
		await route.fulfill({ response });
	});
	await page.goto(href!);
	await expect(page.getByRole('main').getByRole('link', { name: story(4) })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Keep unread' })).toHaveAttribute('aria-pressed', 'false');
	await page.unrouteAll({ behavior: 'ignoreErrors' }); // a check for news may still be held up
});

test('settings open over the reader and give way to Escape, the backdrop and Back', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	await page.getByRole('main').getByRole('link', { name: story(2) }).click();
	await expect(page.getByRole('article')).toContainText('Text of story 2.');
	const reading = page.url();
	const settings = page.getByRole('dialog', { name: 'Settings' });
	const open = async () => {
		await page.getByRole('link', { name: 'Settings' }).click();
		await expect(settings).toBeVisible();
	};
	await open();
	await expect(settings).toBeVisible();
	await expect(page.locator('.prose', { hasText: 'Text of story 2.' })).toBeVisible();

	await settings.getByRole('link', { name: 'People' }).click();
	await expect(settings.getByRole('heading', { name: 'People' })).toBeVisible();
	await page.goBack();
	await expect(settings).toBeHidden();
	await expect(page).toHaveURL(reading);

	await open();
	await expect(settings).toBeFocused(); // not its first link
	await page.keyboard.press('Escape');
	await expect(settings).toBeHidden();
	await expect(page).toHaveURL(reading);

	await open();
	await expect(settings).toBeVisible();
	await page.mouse.click(5, 5);
	await expect(settings).toBeHidden();
	await expect(page.getByRole('article')).toContainText('Text of story 2.');
});

test('a menu inside settings closes before settings do', async ({ page }) => {
	await setUp(page);
	await page.request.post('/api/v1/users', { data: { username: 'guest', password: 'a long password' } });
	await page.goto('/?settings=people');
	await page.getByRole('button', { name: 'Options for guest' }).click();
	await expect(page.getByRole('menuitem', { name: 'Delete account' })).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(page.getByRole('menuitem', { name: 'Delete account' })).toBeHidden();
	await expect(page.getByRole('dialog', { name: 'Settings' })).toBeVisible();
});

test('a hidden tab lets go of its connection and catches up when shown', async ({ page, site, data }) => {
	await setUp(page);
	await follow(page, site.url);
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
	const show = (visible: boolean) =>
		page.evaluate((visible) => {
			Object.defineProperty(document, 'hidden', { value: !visible, configurable: true });
			document.dispatchEvent(new Event('visibilitychange'));
		}, visible);
	await show(false);
	site.items.unshift({ title: 'Missed story', body: '<p>Text.</p>', date: new Date() });
	waitAMinute(data);
	await page.request.post('/api/v1/feeds/refresh');
	await expect
		.poll(async () => (await (await page.request.get('/api/v1/feeds')).json()).feeds[0].unread)
		.toBe(81);
	await page.waitForTimeout(1000); // longer than the page waits before it looks
	await expect(page.getByRole('button', { name: /^Show .* new article/ })).toBeHidden({ timeout: 1 });
	// The counts may be reloaded meanwhile, as Settings do. The new article must still be noticed.
	await page.getByRole('link', { name: 'Settings' }).click();
	await page.getByRole('dialog').getByRole('link', { name: 'Feeds' }).click();
	await expect(page.getByRole('navigation', { name: 'Feeds' }).getByRole('link', { name: /Village News/, includeHidden: true })).toContainText('81');
	await page.keyboard.press('Escape');
	await show(true);
	await page.getByRole('button', { name: 'Show 1 new article' }).click();
	await expect(page.getByRole('main').getByRole('link', { name: /Missed story/ })).toBeVisible();
});

test('feeds show the icon of their site, served by DailyRill itself', async ({ page, site }) => {
	const elsewhere: string[] = [];
	page.on('request', (r) => r.url().startsWith(site.url) && !r.url().endsWith('/x') && elsewhere.push(r.url()));
	await setUp(page);
	await follow(page, site.url);
	const icon = page.getByRole('navigation', { name: 'Feeds' }).getByRole('listitem').filter({ hasText: 'Village News' }).locator('img');
	await expect(icon).toBeVisible();
	await expect.poll(() => icon.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBe(32);
	expect(elsewhere).toEqual([]);
});

test('live updates come back after a proxy answered with an error page', async ({ page, site, data }) => {
	await page.clock.install();
	let down = true;
	await page.route('**/api/v1/events', (route) => (down ? route.fulfill({ status: 502, body: 'Bad gateway' }) : route.continue()));
	await setUp(page);
	await follow(page, site.url);
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
	down = false;
	const connected = page.waitForRequest('**/api/v1/events');
	await page.clock.fastForward(11_000);
	await connected;
	site.items.unshift({ title: 'After the outage', body: '<p>Text.</p>', date: new Date() });
	waitAMinute(data);
	await page.keyboard.press('r');
	await page.clock.runFor(1000);
	await page.getByRole('button', { name: 'Show 1 new article' }).click();
	await expect(page.getByRole('main').getByRole('link', { name: /After the outage/ })).toBeVisible();
});

test('files missing during an update do not break the page', async ({ browser, server }) => {
	// The service worker would hide the problem. It needs HTTPS, so many people do not have it.
	const page = await (await browser.newContext({ baseURL: server, serviceWorkers: 'block' })).newPage();
	await setUp(page);
	const fail = async (pattern: string, times: number) => {
		await page.route(pattern, (route) => route.fulfill({ status: 404, body: 'not found' }), { times });
	};
	await fail('**/_app/immutable/entry/start*', 2);
	await page.goto(server);
	await expect(page.getByText('Follow your first site')).toBeVisible({ timeout: 15_000 });

	// The same for a part that loads later: Settings open after the reload.
	await fail('**/_app/immutable/chunks/*', 1);
	await page.getByRole('link', { name: 'Settings' }).click();
	await expect(page.getByRole('dialog', { name: 'Settings' })).toBeVisible({ timeout: 15_000 });
});

test('a click without a connection does not lose the article', async ({ browser, server, site }) => {
	const context = await browser.newContext({ baseURL: server, serviceWorkers: 'block' });
	const page = await context.newPage();
	await setUp(page);
	await follow(page, site.url);
	await page.getByRole('main').getByRole('link', { name: story(1) }).click();
	await expect(page.getByRole('article')).toContainText('Text of story 1.');

	await context.setOffline(true);
	await page.getByRole('link', { name: 'Settings' }).click();
	await expect(page.getByText('No connection to the server')).toBeVisible();
	await page.waitForTimeout(1500); // a reload would come after a second
	await expect(page.getByRole('article')).toContainText('Text of story 1.');

	await context.setOffline(false);
	await page.getByRole('link', { name: 'Settings' }).click();
	await expect(page.getByRole('dialog', { name: 'Settings' })).toBeVisible({ timeout: 15_000 });
});

test('settings follow the account', async ({ page, browser, server }) => {
	await setUp(page);
	const html = page.locator('html');
	await page.getByRole('link', { name: 'Settings' }).click();
	const saved = page.waitForResponse((r) => r.url().endsWith('/me/settings') && r.ok());
	await page.getByRole('radio', { name: 'Light' }).check({ force: true });
	await page.getByRole('radio', { name: 'Violet' }).check({ force: true });
	await saved;

	const elsewhere = await browser.newContext({ baseURL: server });
	const other = await elsewhere.newPage();
	await other.goto('/');
	await expect(other.locator('html')).toHaveAttribute('data-theme', 'dark');
	await other.getByLabel('Username').fill(USER);
	await other.getByLabel('Password').fill(PASSWORD);
	await other.getByRole('button', { name: 'Log in' }).click();
	await expect(other.locator('html')).toHaveAttribute('data-theme', 'light');
	await other.getByRole('link', { name: 'Settings' }).click();
	await expect(other.getByRole('radio', { name: 'Violet' })).toBeChecked();

	// A change without a connection is kept, and sent later.
	await elsewhere.setOffline(true);
	const failed = other.waitForEvent('requestfailed', (r) => r.url().endsWith('/me/settings'));
	await other.getByRole('radio', { name: 'Dark' }).check({ force: true });
	await failed;
	await elsewhere.setOffline(false);
	const sent = other.waitForResponse((r) => r.url().endsWith('/me/settings') && r.ok());
	await other.reload();
	await sent;
	await expect(other.locator('html')).toHaveAttribute('data-theme', 'dark');
	await page.reload();
	await expect(html).toHaveAttribute('data-theme', 'dark');
});

test('removing old articles is confirmed first', async ({ page }) => {
	await setUp(page);
	await page.goto('/?settings=feeds');
	const choice = page.getByRole('combobox', { name: 'Remove read articles' });
	await expect(choice).toHaveValue('0');
	await choice.selectOption('3 months after reading');
	await page.getByRole('button', { name: 'Cancel' }).click();
	await expect(choice).toHaveValue('0');
	await choice.selectOption('3 months after reading');
	await expect(page.getByText('They cannot be brought back')).toBeVisible();
	await page.getByRole('button', { name: 'Remove', exact: true }).click();
	await expect(choice).toHaveValue('3');
	await page.reload();
	await expect(choice).toHaveValue('3');
	await choice.selectOption('Never');
	await expect(page.getByText('Saved')).toBeVisible();
	await expect(choice).toHaveValue('0');
});

test('a star shows up under Starred even if saving it is slow', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	await page.getByRole('main').getByRole('link', { name: story(1) }).click();
	await expect(page.getByRole('article')).toContainText('Text of story 1.');
	await page.route('**/api/v1/articles/*', async (route) => {
		if (route.request().method() === 'PATCH') await new Promise((ok) => setTimeout(ok, 700));
		await route.continue();
	});
	await page.keyboard.press('s');
	await page.getByRole('navigation', { name: 'Feeds' }).getByRole('link', { name: 'Starred' }).click();
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
	await page.unrouteAll({ behavior: 'ignoreErrors' });
});

for (const [name, env, text] of [
	['as usual', {}, 'makes a backup every day, checks it for damage, and keeps the last 7.'],
	['as set up', { DAILYRILL_BACKUP_EVERY: '7d', DAILYRILL_BACKUP_KEEP: '1' }, 'makes a backup every 7 days, checks it for damage, and keeps the latest one.'],
	['off', { DAILYRILL_BACKUP_EVERY: 'off' }, 'Automatic backups are off.']
] as const)
	test.describe(() => {
		test.use({ env });
		test(`Settings show the backup schedule: ${name}`, async ({ page }) => {
			await setUp(page);
			await page.goto('/?settings=backups');
			const dialog = page.getByRole('dialog');
			await expect(dialog.getByText(text)).toBeVisible();
			await dialog.getByRole('button', { name: 'Back up now' }).click();
			await expect(page.getByText('Backup made and checked')).toBeVisible();
			await expect(dialog.getByRole('listitem').filter({ hasText: 'KB' })).toHaveCount(1);
		});
	});

test('everything can be exported, and imported again', async ({ page, site }, info) => {
	await setUp(page);
	await follow(page, site.url);
	const list = page.getByRole('main');
	await list.getByRole('link', { name: story(1) }).click();
	await expect(page.getByRole('article')).toContainText('Text of story 1.');
	await page.keyboard.press('s');
	await expect(page.getByRole('button', { name: 'Star' })).toHaveAttribute('aria-pressed', 'true');

	await page.goto('/?settings=import-export');
	const settings = page.getByRole('dialog');
	const [saved] = await Promise.all([page.waitForEvent('download'), settings.getByRole('link', { name: 'Export everything' }).click()]);
	expect(saved.suggestedFilename()).toMatch(/^dailyrill-export-\d{4}-\d\d-\d\d\.zip$/);
	const file = info.outputPath('data.zip');
	await saved.saveAs(file);

	const feeds = (await (await page.request.get('/api/v1/feeds')).json()).feeds;
	expect((await page.request.delete('/api/v1/feeds/' + feeds[0].id)).ok()).toBe(true);
	await page.reload();
	await settings.getByLabel('Import a file').setInputFiles(file);
	await expect(settings.getByText('Added 1 feed and 80 articles.')).toBeVisible();
	await settings.getByLabel('Import a file').setInputFiles(file);
	await expect(settings.getByText('Everything in this file was already here.')).toBeVisible();
	await settings.getByLabel('Import a file').setInputFiles({ name: 'x.zip', mimeType: 'application/zip', buffer: Buffer.from('PKhello') });
	await expect(settings.getByRole('alert')).toHaveText('This file is not an export from DailyRill or FreshRSS.');
	await settings.getByLabel('Import a file').setInputFiles({ name: 'x.opml', mimeType: 'text/xml', buffer: Buffer.from('hello') });
	await expect(settings.getByRole('alert')).toHaveText('This is not a valid OPML file.');

	await page.goto('/?starred=1');
	await expect(page.getByRole('main').getByRole('link', { name: /Story/ })).toHaveCount(1);
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
	await expect(page.getByRole('navigation', { name: 'Feeds' }).getByRole('link', { name: /Village News/ })).toContainText('79');
});

test('articles, stars and read marks can be imported from FreshRSS', async ({ page }, info) => {
	const file = info.outputPath('freshrss_ann_db.sqlite');
	const db = new DatabaseSync(file);
	db.exec(`
		CREATE TABLE category (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE feed (id INTEGER PRIMARY KEY, url TEXT, category INT, name TEXT, ttl INT);
		CREATE TABLE entry (id INTEGER PRIMARY KEY, guid TEXT, title TEXT, content TEXT, link TEXT, date INT, is_read INT, is_favorite INT, id_feed INT);
		INSERT INTO category VALUES (1, 'Uncategorized'), (2, 'News &amp; co');
		INSERT INTO feed VALUES (1, 'http://127.0.0.1:9/feed', 2, 'Old friend', -3600);
		INSERT INTO entry VALUES (1, 'a', 'Read there', 'x', '', 1700000000, 1, 0, 1), (2, 'b', 'Starred &amp; unread', '<p>Hello</p>', '', 1700000001, 0, 1, 1);
	`);
	db.close();
	await setUp(page);
	await page.getByLabel('Import a file').setInputFiles(file);
	const settings = page.getByRole('dialog');
	await expect(settings.getByText('Added 1 feed and 2 articles.')).toBeVisible();
	await expect(settings.getByRole('listitem').filter({ hasText: 'muted in FreshRSS' })).toContainText('Old friend');
	await page.goto('/?starred=1');
	await page.getByRole('main').getByRole('link', { name: 'Starred & unread' }).click();
	await expect(page.getByRole('article')).toContainText('Hello');
	await expect(page.getByRole('navigation', { name: 'Feeds' }).getByRole('link', { name: 'News & co' })).toBeVisible();
});

test('a password that is easy to guess is refused, with a reason', async ({ page }) => {
	await page.goto('/');
	await page.getByLabel('Username').fill('marta');
	await page.getByLabel('Password').fill('Marta-2026-!!');
	await page.getByRole('button', { name: 'Create account' }).click();
	await expect(page.getByRole('alert')).toContainText('easy to guess');
	await page.getByLabel('Password').fill('seven quiet lamps');
	await page.getByRole('button', { name: 'Create account' }).click();
	await expect(page.getByText('Follow your first site')).toBeVisible();
});

test('mark all read says so when there is nothing to mark', async ({ page, site }) => {
	await setUp(page);
	const button = page.getByRole('button', { name: 'Mark all read' });
	const nothing = page.getByText('There is nothing to mark as read.');
	await button.click();
	await expect(nothing).toBeVisible();
	await follow(page, site.url);
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
	await button.click();
	await expect(page.getByText('Marked 80 articles read')).toBeVisible();
	await button.click();
	await expect(nothing).toBeVisible();
});

test('unread counts that arrive late do not replace newer ones', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	const count = page.getByRole('navigation', { name: 'Feeds' }).getByRole('link', { name: /Village News/ });
	await expect(count).toContainText('80');

	/** Holds the next answer back after the server has written it. */
	async function holdNext() {
		let written = () => {};
		let release = () => {};
		const ready = new Promise<void>((ok) => (written = ok));
		const late = new Promise<void>((ok) => (release = ok));
		await page.route(
			'**/api/v1/feeds',
			async (route) => {
				const answer = await route.fetch();
				written();
				await late;
				await route.fulfill({ response: answer });
			},
			{ times: 1 }
		);
		const arrived = page.waitForResponse('**/api/v1/feeds');
		return { ready, arrive: async () => (release(), (await arrived).finished()) };
	}

	let old = await holdNext();
	await page.request.post('/api/v1/feeds', { data: { url: site.url + '/river.xml' } }); // makes the page look
	await old.ready;
	await page.getByRole('main').getByRole('link', { name: story(1) }).click();
	await expect(count).toContainText('79');
	await old.arrive();
	await expect(page.getByRole('link', { name: /River Watch/ })).toBeVisible(); // and what is new still shows up
	await expect(count).toContainText('79');

	await page.getByRole('link', { name: 'Settings' }).click();
	old = await holdNext();
	await page.getByRole('navigation', { name: 'Settings' }).getByRole('link', { name: 'Feeds' }).click(); // looks as well
	await old.ready;
	await page.keyboard.press('Escape');
	await page.getByRole('button', { name: 'Mark all read' }).click();
	await expect(count).not.toContainText('79');
	await old.arrive();
	await page.waitForTimeout(300);
	await expect(count).not.toContainText('79');
});
