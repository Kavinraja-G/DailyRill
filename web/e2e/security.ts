// What several tests about logging in need.
import { createServer, type AddressInfo } from 'node:net';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';

/** Settings for a server that knows its own address, which passkeys and login providers need. */
export async function ownAddress() {
	const probe = createServer().listen(0, '127.0.0.1');
	await new Promise((ok) => probe.on('listening', ok));
	const { port } = probe.address() as AddressInfo;
	await new Promise((ok) => probe.close(ok));
	return { DAILYRILL_LISTEN: `127.0.0.1:${port}`, DAILYRILL_BASE_URL: `http://localhost:${port}` };
}

/** Makes every login look an hour old. */
export function anHourLater(data: string) {
	const db = new DatabaseSync(join(data, 'dailyrill.db'), { timeout: 5000 });
	db.exec('UPDATE sessions SET created_at = created_at - 3600');
	db.close();
}
