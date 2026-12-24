import { expect, follow, PASSWORD, setUp, test, USER } from './server';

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

test('new articles are announced without moving the list', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	await expect(page.getByRole('main').getByRole('link', { name: story(1) })).toBeVisible();
	site.items.unshift({ title: 'Flood warning', body: '<p>Water rises.</p>', date: new Date() });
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

	await page.goto('/settings');
	const download = page.waitForEvent('download');
	await page.getByRole('button', { name: 'Export OPML' }).click();
	const file = await (await download).path();
	await page.goto('/');
	await feeds.getByRole('listitem').filter({ hasText: 'The river' }).last().hover();
	await page.getByRole('button', { name: 'Options for The river' }).click();
	await page.getByRole('menuitem', { name: 'Unfollow' }).click();
	await page.getByRole('button', { name: 'Unfollow' }).click();
	await expect(feeds.getByRole('link', { name: /The river/ })).toBeHidden();

	await page.goto('/settings');
	await page.getByLabel('Import OPML').setInputFiles(file);
	await expect(page.getByText('Added 1 feeds')).toBeVisible();
	await page.goto('/');
	await expect(feeds.getByRole('link', { name: /The river/ })).toContainText('80');
});

test('an admin adds someone, who sees only their own feeds', async ({ page, site, browser, server }) => {
	await setUp(page);
	await follow(page, site.url);
	await page.goto('/settings');
	const form = page.locator('form').filter({ hasText: 'Add someone' });
	await form.getByLabel('Username').fill('guest');
	await form.getByLabel('Password').fill('another password');
	await form.getByRole('button', { name: 'Create account' }).click();
	await expect(page.getByText('Created guest')).toBeVisible();
	await page.getByRole('button', { name: 'Back up now' }).click();
	await expect(page.getByText('Backup made and checked')).toBeVisible();

	const other = await (await browser.newContext({ baseURL: server })).newPage();
	await other.goto('/settings');
	await expect(other).toHaveURL(/\/login$/);
	await other.getByLabel('Username').fill('guest');
	await other.getByLabel('Password').fill('wrong password');
	await other.getByRole('button', { name: 'Log in' }).click();
	await expect(other.getByRole('alert')).toContainText('wrong');
	await other.getByLabel('Password').fill('another password');
	await other.getByRole('button', { name: 'Log in' }).click();
	await expect(other.getByText('Follow your first site')).toBeVisible();
	await other.goto('/settings');
	await expect(other.getByRole('heading', { name: 'People' })).toHaveCount(0);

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
	await page.goto('/settings');
	const water = () => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--water').trim());
	await expect(page.getByRole('radio', { name: 'Dark' })).toBeChecked();
	await page.getByText('Light', { exact: true }).click();
	const original = await water();
	await page.getByTitle('Violet').click();
	expect(await water()).toBe('#7447c7');
	// Visible right here, not only on the next page.
	await expect(page.locator('label', { hasText: 'Light' })).toHaveCSS('background-color', 'rgb(116, 71, 199)');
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
