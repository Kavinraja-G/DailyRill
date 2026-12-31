import type { Locator, Page } from '@playwright/test';
import { expect, follow, setUp, test, waitAMinute } from './server';

const story = (n: number) => new RegExp(`Story ${n}(?!\\d)`);

/** Moves a finger over something. It starts in the middle, or at `from` pixels from the left. */
async function drag(page: Page, on: Locator, dx: number, dy: number, from?: number) {
	const box = (await on.boundingBox())!;
	const [x, y] = [from ?? box.x + box.width / 2, box.y + Math.min(box.height / 2, 200)];
	const steps = Array.from({ length: 11 }, (_, i) => ({ x: x + (dx * i) / 10, y: y + (dy * i) / 10 }));
	if (page.context().browser()!.browserType().name() === 'chromium') {
		// Real touches, which also scroll.
		const cdp = await page.context().newCDPSession(page);
		for (const [i, at] of steps.entries()) await cdp.send('Input.dispatchTouchEvent', { type: i ? 'touchMove' : 'touchStart', touchPoints: [at] });
		await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
		await cdp.detach();
		return;
	}
	await page.evaluate((steps) => {
		const target = document.elementFromPoint(steps[0].x, steps[0].y)!;
		const send = (type: string, touches: { clientX: number; clientY: number }[]) =>
			target.dispatchEvent(Object.assign(new Event(type, { bubbles: true, cancelable: true }), { touches }));
		steps.forEach((at, i) => send(i ? 'touchmove' : 'touchstart', [{ clientX: at.x, clientY: at.y }]));
		send('touchend', []);
	}, steps);
}

test('swiping in the list marks articles read or unread, and stars them', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	const row = page.getByRole('main').getByRole('link', { name: story(2) });
	await expect(row).toContainText('Unread:');
	await drag(page, row, 40, 0);
	await drag(page, row, 100, 90);
	await drag(page, row, 150, 0, 10); // from the edge, which belongs to the phone
	await expect(row).toContainText('Unread:');
	await page.getByRole('main').getByRole('link', { name: story(1) }).scrollIntoViewIfNeeded();

	await drag(page, row, 120, 0);
	await expect(row).not.toContainText('Unread:');
	await drag(page, row, -120, 0);
	await expect(row).toContainText('Starred:');
	await expect(row).not.toContainText('Unread:');
	await expect(page.getByRole('article')).toBeHidden(); // a swipe is not a tap
	await page.reload();
	await expect(page.getByRole('main').getByRole('link', { name: story(3) })).toBeVisible();
	await expect(row).toHaveCount(0); // the server knows that it was read

	await page.getByText('All', { exact: true }).click();
	await expect(row).toContainText('Starred:');
	await page.getByTitle('Grid').click();
	await drag(page, row, 120, 0);
	await expect(row).toContainText('Unread:');
});

test('swiping in an article goes to the next and the previous one', async ({ page, site }) => {
	site.items[1].body = `<p>Text of story 2.</p><table><tr>${'<td>a wide table</td>'.repeat(30)}</tr></table><p>${'More text. '.repeat(500)}</p>`;
	await setUp(page);
	await follow(page, site.url);
	await page.getByRole('main').getByRole('link', { name: story(1) }).click();
	const article = page.getByRole('article');
	const heading = article.getByRole('heading');
	await expect(article).toContainText('Text of story 1.');
	await drag(page, heading, 150, 0); // there is no previous one
	await drag(page, heading, -50, 0);
	await expect(heading).toHaveText('Story 1');
	await drag(page, heading, -150, 0);
	await expect(article).toContainText('Text of story 2.');

	const table = article.locator('table');
	await drag(page, table, -150, 0);
	await expect(heading).toHaveText('Story 2');
	if (test.info().project.name === 'android') expect(await table.evaluate((t) => t.scrollLeft)).toBeGreaterThan(50);
	await drag(page, heading, 0, -150);
	if (test.info().project.name === 'android') expect(await heading.evaluate((h) => h.getBoundingClientRect().top)).toBeLessThan(0);
	await expect(heading).toHaveText('Story 2');
	// While the page still glides on, a touch only stops it.
	await expect(async () => {
		await drag(page, article.getByText('More text.'), 150, 0);
		await expect(heading).toHaveText('Story 1', { timeout: 500 });
	}).toPass();

	// The buttons are within reach of a thumb.
	const button = (await page.getByRole('button', { name: 'Next article' }).boundingBox())!;
	expect(button.y).toBeGreaterThan(page.viewportSize()!.height * 0.85);
	expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(page.viewportSize()!.width);
	await page.getByRole('button', { name: 'Text options' }).click();
	await page.getByRole('button', { name: 'Larger' }).click({ trial: true });
});

test('reading on past the first page, and back to where it stopped', async ({ page, site }) => {
	await setUp(page);
	await follow(page, site.url);
	const list = page.getByRole('main');
	await list.getByRole('link', { name: story(1) }).click();
	const heading = page.getByRole('article').getByRole('heading');
	for (let n = 2; n <= 65; n++) {
		await page.getByRole('button', { name: 'Next article' }).click();
		await expect(heading).toHaveText(`Story ${n}`);
	}
	await page.getByRole('button', { name: 'Close article' }).click();
	await expect(list.getByRole('link', { name: story(65) })).toBeInViewport();
});

test('pulling the list down checks for new articles', async ({ page, site, data }) => {
	await setUp(page);
	await follow(page, site.url);
	const list = page.getByRole('main');
	await expect(list.getByRole('link', { name: story(1) })).toBeVisible();
	site.items.unshift({ title: 'Flood warning', body: '<p>Water rises.</p>', date: new Date() });
	waitAMinute(data);
	await drag(page, list.getByRole('link', { name: story(1) }), 0, 40);
	await expect(page.getByText('Checking')).toBeHidden();
	await drag(page, list.getByRole('link', { name: story(1) }), 0, 200);
	await expect(page.getByText('Checking all feeds').or(page.getByText('Checking Village News'))).toBeVisible();
	await page.getByRole('button', { name: 'Show 1 new article' }).click();
	await expect(list.getByRole('link', { name: /Flood warning/ })).toBeVisible();
});

test('mark all read can be undone, also after a failure', async ({ page, site, context }) => {
	await setUp(page);
	await follow(page, site.url);
	const list = page.getByRole('main');
	await drag(page, list.getByRole('link', { name: story(2) }), 120, 0);
	await expect(list.getByRole('link', { name: story(2) })).not.toContainText('Unread:');
	await page.getByRole('button', { name: 'Mark all read' }).click();
	await expect(page.getByText('Marked 79 articles read')).toBeVisible();
	await expect(list.getByRole('link', { name: story(1) })).not.toContainText('Unread:');
	await context.setOffline(true);
	await page.getByRole('button', { name: 'Undo' }).click();
	await expect(page.getByText('The server cannot be reached')).toBeVisible();
	await context.setOffline(false);
	await page.getByRole('button', { name: 'Undo' }).click();
	await expect(list.getByRole('link', { name: story(1) })).toContainText('Unread:');
	await expect(list.getByRole('link', { name: story(2) })).toHaveCount(0); // it was read before
	await expect(page).toHaveTitle(/^\(79\)/);
});
