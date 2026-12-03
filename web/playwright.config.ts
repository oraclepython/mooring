import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
	testDir: 'e2e',
	fullyParallel: false,
	workers: 1,
	timeout: 120_000,
	reporter: 'line',
	use: {
		baseURL: process.env.MOORING_E2E_URL,
		ignoreHTTPSErrors: true
	},
	projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }]
});
