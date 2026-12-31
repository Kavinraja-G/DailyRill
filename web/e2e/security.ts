// What several tests about logging in need.
import { test } from '@playwright/test';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';

/**
 * Settings for a server that knows its own address, which passkeys and login providers need.
 * Each worker has a port of its own, below those that the system gives to others.
 */
export function ownAddress() {
	const port = 20100 + test.info().parallelIndex;
	return { DAILYRILL_LISTEN: `127.0.0.1:${port}`, DAILYRILL_BASE_URL: `http://localhost:${port}` };
}

/** Makes every login look an hour old. */
export function anHourLater(data: string) {
	const db = new DatabaseSync(join(data, 'dailyrill.db'), { timeout: 5000 });
	db.exec('UPDATE sessions SET created_at = created_at - 3600');
	db.close();
}
