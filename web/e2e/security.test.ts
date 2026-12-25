import { createHmac } from 'node:crypto';
import type { Browser, Page } from '@playwright/test';
import { anHourLater, ownAddress } from './security';
import { expect, PASSWORD, setUp, test as base, USER } from './server';

const test = base.extend({ env: async ({}, use) => use(await ownAddress()) });

/** What an authenticator app shows, now or some half minutes later. */
function appCode(key: string, later = 0) {
	const bits = [...key].map((c) => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')).join('');
	const secret = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)));
	const step = Buffer.alloc(8);
	step.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000) + later));
	const mac = createHmac('sha1', secret).update(step).digest();
	return String((mac.readUInt32BE(mac[19] & 15) & 0x7fffffff) % 1_000_000).padStart(6, '0');
}

async function openSecurity(page: Page) {
	await page.goto('/?settings=security');
	await expect(page.getByRole('heading', { name: /^Two-factor login is/ })).toBeVisible();
}

async function newPage(browser: Browser, server: string) {
	return (await browser.newContext({ baseURL: server })).newPage();
}

async function password(page: Page, name = USER, word = PASSWORD) {
	await page.goto('/login');
	await page.getByLabel('Username').fill(name);
	await page.getByLabel('Password').fill(word);
	await page.getByRole('button', { name: 'Log in', exact: true }).click();
}

const inside = (page: Page) => page.getByText('Follow your first site');

/** Sets the app up and returns its key and the recovery codes. */
async function setUpApp(page: Page) {
	await page.getByRole('button', { name: 'Set up app' }).click();
	const dialog = page.getByRole('dialog', { name: 'Set up your app' });
	await dialog.getByText("Can't scan it?").click();
	const key = (await dialog.locator('.select-all').innerText()).replaceAll(' ', '');
	const picture = dialog.getByRole('img', { name: 'QR code' });
	expect(await picture.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0);
	await dialog.getByLabel('Code that the app shows').fill('000000');
	await dialog.getByRole('button', { name: 'Turn on' }).click();
	await expect(dialog.getByRole('alert')).toContainText('wrong');
	await dialog.getByLabel('Code that the app shows').fill(appCode(key));
	await dialog.getByRole('button', { name: 'Turn on' }).click();
	return { key, codes: await saveCodes(page) };
}

async function saveCodes(page: Page) {
	const dialog = page.getByRole('dialog', { name: 'Save your recovery codes' });
	await expect(dialog.getByRole('listitem')).toHaveCount(10);
	const codes = await dialog.getByRole('listitem').allInnerTexts();
	await page.mouse.click(5, 5); // a click beside it must not lose them
	await expect(dialog).toBeVisible();
	await dialog.getByRole('button', { name: 'I have saved them' }).click();
	await expect(dialog).toBeHidden();
	return codes;
}

/** A device that says yes to every passkey question, unless told otherwise. */
async function device(page: Page) {
	const cdp = await page.context().newCDPSession(page);
	await cdp.send('WebAuthn.enable');
	const { authenticatorId } = await cdp.send('WebAuthn.addVirtualAuthenticator', {
		options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true }
	});
	return {
		count: async () => (await cdp.send('WebAuthn.getCredentials', { authenticatorId })).credentials.length,
		recognises: (isUserVerified: boolean) => cdp.send('WebAuthn.setUserVerified', { authenticatorId, isUserVerified })
	};
}

test('an authenticator app and recovery codes', async ({ page, browser, server }) => {
	await setUp(page);
	const elsewhere = await newPage(browser, server);
	await password(elsewhere);
	await expect(inside(elsewhere)).toBeVisible();

	await openSecurity(page);
	await expect(page.getByRole('heading', { name: 'Two-factor login is off' })).toBeVisible();
	const { key, codes } = await setUpApp(page);
	await expect(page.getByRole('heading', { name: 'Two-factor login is on' })).toBeVisible();
	await expect(page.getByText('10 codes left')).toBeVisible();
	await elsewhere.reload();
	await expect(elsewhere).toHaveURL(/\/login$/);

	// With the app.
	await password(elsewhere);
	const code = elsewhere.getByLabel('Code from your authenticator app');
	await expect(code).toBeFocused();
	await expect(code).toHaveAttribute('autocomplete', 'one-time-code');
	await code.fill('000000');
	await elsewhere.getByRole('button', { name: 'Log in', exact: true }).click();
	await expect(elsewhere.getByRole('alert')).toContainText('This code is wrong');
	const next = appCode(key, 1);
	await code.fill(next.slice(0, 3) + ' ' + next.slice(3));
	await elsewhere.getByRole('button', { name: 'Log in', exact: true }).click();
	await expect(inside(elsewhere)).toBeVisible();

	// Without the phone.
	const third = await newPage(browser, server);
	await password(third);
	await third.getByRole('button', { name: 'Use a recovery code' }).click();
	await third.getByLabel('Recovery code').fill(codes[0]);
	await third.getByRole('button', { name: 'Log in', exact: true }).click();
	await expect(inside(third)).toBeVisible();
	await expect(third.getByText('You have 9 recovery codes left')).toBeVisible();

	// Three devices are logged in. One is logged out, then all others.
	await openSecurity(page);
	const devices = page.getByRole('button', { name: /^Log out Chrome on/ });
	await expect(devices).toHaveCount(2);
	await expect(page.getByText('This device')).toHaveCount(1);
	await devices.first().click();
	await expect(devices).toHaveCount(1);
	await page.getByRole('button', { name: 'Log out all others' }).click();
	await expect(devices).toHaveCount(0);
	for (const other of [elsewhere, third]) {
		await other.reload();
		await expect(other).toHaveURL(/\/login$/);
	}

	await page.getByRole('button', { name: 'Turn off', exact: true }).click();
	await page.getByRole('dialog', { name: 'Turn off the authenticator app?' }).getByRole('button', { name: 'Turn off' }).click();
	await expect(page.getByRole('heading', { name: 'Two-factor login is off' })).toBeVisible();
	await password(third);
	await expect(inside(third)).toBeVisible();
});

test('a passkey instead of a password', async ({ page }) => {
	const phone = await device(page);
	await setUp(page);
	await openSecurity(page);

	// Cancelled first: nothing may change.
	await phone.recognises(false);
	const add = page.getByRole('dialog', { name: 'Add a passkey' });
	await page.getByRole('button', { name: 'Add a passkey' }).click();
	await expect(add.getByLabel('Name')).toHaveValue(/^Chrome on /);
	await add.getByLabel('Name').fill('My phone');
	await add.getByRole('button', { name: 'Continue' }).click();
	await expect(add.getByRole('alert')).toContainText('No passkey was used');
	expect(await phone.count()).toBe(0);

	await phone.recognises(true);
	await add.getByRole('button', { name: 'Continue' }).click();
	await saveCodes(page);
	await expect(page.getByText('My phone')).toBeVisible();
	await expect(page.getByText('Not used yet')).toBeVisible();
	expect(await phone.count()).toBe(1);

	// The same device again.
	await page.getByRole('button', { name: 'Add a passkey' }).click();
	await add.getByRole('button', { name: 'Continue' }).click();
	await expect(add.getByRole('alert')).toContainText('already has a passkey');
	await add.getByRole('button', { name: 'Close' }).click();

	const logOut = async () => {
		await page.goto('/?settings=account');
		await page.getByRole('button', { name: 'Log out' }).click();
		await expect(page).toHaveURL(/\/login$/);
	};
	await logOut();
	await phone.recognises(false);
	await page.getByRole('button', { name: 'Log in with a passkey' }).click();
	await expect(page.getByRole('alert')).toContainText('No passkey was used');
	await phone.recognises(true);
	await page.getByRole('button', { name: 'Log in with a passkey' }).click();
	await expect(inside(page)).toBeVisible();

	// As the second step.
	await logOut();
	await password(page);
	await page.getByRole('button', { name: 'Use your passkey' }).click();
	await expect(inside(page)).toBeVisible();

	await openSecurity(page);
	await expect(page.getByText('Not used yet')).toBeHidden();
	await page.getByRole('button', { name: 'Remove My phone' }).click();
	await page.getByRole('dialog', { name: 'Remove My phone?' }).getByRole('button', { name: 'Remove passkey' }).click();
	await expect(page.getByRole('heading', { name: 'Two-factor login is off' })).toBeVisible();
	await logOut();
	await page.getByRole('button', { name: 'Log in with a passkey' }).click();
	await expect(page.getByRole('alert')).toContainText('does not work here');
});

test('changes to the account are confirmed with a new login', async ({ page, data, browser, server }) => {
	await setUp(page);
	await openSecurity(page);
	const { key, codes } = await setUpApp(page);
	anHourLater(data);

	const confirm = page.getByRole('dialog', { name: "Confirm it's you" });
	await page.getByRole('button', { name: 'Change password' }).click();
	const change = page.getByRole('dialog', { name: 'Change password' });
	await change.getByLabel('New password').fill('some other words 27');
	await change.getByRole('button', { name: 'Save password' }).click();
	await confirm.getByRole('button', { name: 'Close' }).click();
	await expect(change.getByRole('alert')).toContainText('Nothing was changed');

	await change.getByRole('button', { name: 'Save password' }).click();
	await expect(confirm.getByLabel('Username')).toHaveCount(0);
	await confirm.getByLabel('Password').fill('wrong password');
	await confirm.getByRole('button', { name: 'Log in' }).click();
	await expect(confirm.getByRole('alert')).toContainText('wrong');
	await confirm.getByLabel('Password').fill(PASSWORD);
	await confirm.getByRole('button', { name: 'Log in' }).click();
	await confirm.getByLabel('Code from your authenticator app').fill(appCode(key, 1));
	await confirm.getByRole('button', { name: 'Log in' }).click();
	await expect(confirm).toBeHidden();
	await expect(page.getByText('Password changed')).toBeVisible();
	await expect(change).toBeHidden();

	const other = await newPage(browser, server);
	await password(other, USER, 'some other words 27');
	await other.getByRole('button', { name: 'Use a recovery code' }).click();
	await other.getByLabel('Recovery code').fill(codes[3].toUpperCase());
	await other.getByRole('button', { name: 'Log in', exact: true }).click();
	await expect(inside(other)).toBeVisible();
});

test('a request with the old cookie does not log the page out', async ({ page, context }) => {
	await setUp(page);
	let refused = 0;
	await page.route('**/api/v1/feeds/refresh', (route) => {
		refused++;
		return route.fulfill({ status: 401, json: { error: { code: 'logged_out', message: 'Log in to continue.' } } });
	});
	await page.getByRole('button', { name: 'Check for new articles' }).click();
	await expect(page.getByText('Log in to continue.')).toBeVisible();
	expect(refused).toBe(1);
	await expect(inside(page)).toBeVisible();

	// The page may notice by itself before this, when it looks for news. So it is a
	// key and not a click, which would wait for a button that is gone.
	await context.clearCookies();
	await page.keyboard.press('r');
	await expect(page).toHaveURL(/\/login$/);
});

test('an admin helps someone who lost their phone', async ({ page, browser, server }) => {
	await setUp(page);
	await page.goto('/?settings=people');
	await page.getByRole('button', { name: 'Add someone' }).click();
	await page.getByLabel('Username').fill('guest');
	await page.getByRole('dialog', { name: 'Add someone' }).getByLabel('Password').fill('first long password');
	await page.getByRole('button', { name: 'Create account' }).click();
	await expect(page.getByText('Created guest')).toBeVisible();

	const guest = await newPage(browser, server);
	await password(guest, 'guest', 'first long password');
	await expect(inside(guest)).toBeVisible();
	await openSecurity(guest);
	await setUpApp(guest);

	await page.reload();
	await expect(page.getByText(/^two-factor login$/)).toBeVisible();
	await page.getByRole('button', { name: 'Options for guest' }).click();
	await page.getByRole('menuitem', { name: 'Turn off two-factor login' }).click();
	await page.getByRole('dialog', { name: 'Turn off two-factor login for guest?' }).getByRole('button', { name: 'Turn off' }).click();
	await expect(page.getByText(/^two-factor login$/)).toBeHidden();
	await password(guest, 'guest', 'first long password');
	await expect(inside(guest)).toBeVisible();
});
