import { createHash, generateKeyPairSync, sign } from 'node:crypto';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, setUp, test as base } from './server';
import { anHourLater, ownAddress } from './security';

/** A login provider that lets everyone in as the same person, and remembers what it was asked. */
class Provider {
	url = '';
	asked: URLSearchParams[] = [];
	#key = generateKeyPairSync('rsa', { modulusLength: 2048 });

	answer(path: string, query: URLSearchParams): unknown {
		if (path === '/.well-known/openid-configuration')
			return {
				issuer: this.url,
				authorization_endpoint: this.url + '/auth',
				token_endpoint: this.url + '/token',
				jwks_uri: this.url + '/keys',
				id_token_signing_alg_values_supported: ['RS256']
			};
		if (path === '/keys') return { keys: [{ ...this.#key.publicKey.export({ format: 'jwk' }), kid: 'k', alg: 'RS256', use: 'sig' }] };
		if (path !== '/token') return undefined;
		const last = this.asked.at(-1)!;
		if (createHash('sha256').update(query.get('code_verifier')!).digest('base64url') !== last.get('code_challenge')) return undefined;
		const now = Math.floor(Date.now() / 1000);
		const encode = (v: object) => Buffer.from(JSON.stringify(v)).toString('base64url');
		const token = `${encode({ alg: 'RS256', kid: 'k' })}.${encode({ iss: this.url, sub: 'person', aud: 'dailyrill', nonce: last.get('nonce'), iat: now, exp: now + 60 })}`;
		return { access_token: 'x', token_type: 'Bearer', id_token: `${token}.${sign('sha256', Buffer.from(token), this.#key.privateKey).toString('base64url')}` };
	}
}

const test = base.extend<{ provider: Provider }>({
	provider: async ({}, use) => {
		const provider = new Provider();
		const http = createServer(async (req, res) => {
			let body = '';
			for await (const chunk of req) body += chunk;
			const url = new URL(req.url!, provider.url);
			if (url.pathname === '/auth') {
				provider.asked.push(url.searchParams);
				res.writeHead(302, { Location: `${url.searchParams.get('redirect_uri')}?code=c&state=${url.searchParams.get('state')}` }).end();
				return;
			}
			const answer = provider.answer(url.pathname, new URLSearchParams(body));
			res.writeHead(answer ? 200 : 400, { 'Content-Type': 'application/json' }).end(JSON.stringify(answer ?? {}));
		});
		await new Promise<void>((ok) => http.listen(0, '127.0.0.1', ok));
		provider.url = `http://127.0.0.1:${(http.address() as AddressInfo).port}`;
		await use(provider);
		http.closeAllConnections();
		http.close();
	},
	env: async ({ provider }, use) =>
		use({ ...(await ownAddress()), DAILYRILL_OIDC_ISSUER: provider.url, DAILYRILL_OIDC_CLIENT_ID: 'dailyrill', DAILYRILL_OIDC_CLIENT_SECRET: 's', DAILYRILL_OIDC_NAME: 'Homelab' })
});

test('connect a login provider, log in with it, and confirm with it', async ({ page, data, provider }) => {
	await setUp(page);
	await page.goto('/?settings=account');
	await page.getByRole('button', { name: 'Connect Homelab' }).click();
	await expect(page.getByText('Connected. You can log in with it.')).toBeVisible();
	await page.getByRole('button', { name: 'Log out' }).click();
	await page.getByRole('link', { name: 'Log in with Homelab' }).click();
	await expect(page.getByText('Follow your first site')).toBeVisible();
	expect(provider.asked.map((q) => q.get('prompt'))).toEqual([null, null]);

	anHourLater(data);
	await page.goto('/?settings=people');
	const add = async () => {
		await page.getByRole('button', { name: 'Add someone' }).click();
		await page.getByLabel('Username').fill('guest');
		await page.getByRole('dialog', { name: 'Add someone' }).getByLabel('Password').fill('first long password');
		await page.getByRole('button', { name: 'Create account' }).click();
	};
	await add();
	await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('link', { name: 'Confirm with Homelab' }).click();
	await expect(page.getByText('Confirmed. You can make your change now.')).toBeVisible();
	await expect(page).toHaveURL(/settings=people$/);
	expect(provider.asked.at(-1)!.get('prompt')).toBe('login');
	await add();
	await expect(page.getByText('Created guest')).toBeVisible();
});
