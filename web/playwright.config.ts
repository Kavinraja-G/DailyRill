import { defineConfig } from '@playwright/test';

export default defineConfig({
	testDir: 'e2e',
	fullyParallel: true, // every test starts its own server
	workers: 4,
	timeout: 30_000,
	reporter: 'list',
	use: { trace: 'retain-on-failure' }
});
