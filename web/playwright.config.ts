import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
	testDir: 'e2e',
	fullyParallel: true, // every test starts its own server
	workers: 4,
	timeout: 30_000,
	reporter: 'list',
	use: { trace: 'retain-on-failure' },
	projects: [
		{ name: 'chromium', testIgnore: 'phone.test.ts' },
		{ name: 'android', testMatch: 'phone.test.ts', use: devices['Pixel 7'] },
		{ name: 'iphone', testMatch: 'phone.test.ts', use: devices['iPhone 15'] } // Safari's engine
	]
});
