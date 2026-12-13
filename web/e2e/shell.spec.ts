import { test, expect } from '@playwright/test';

const token = process.env.MOORING_E2E_TOKEN ?? '';

test('log in, edit a global option, test, deploy, log out', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');

	// Restarting dhcpd on the host's Docker bridge makes Chromium abort in-flight
	// requests with net::ERR_NETWORK_CHANGED. Send the deploy POST from Node
	// (same request, same cookies and headers) so the browser stack is not involved.
	await page.route('**/v1/deployments', async (route) => {
		if (route.request().method() !== 'POST') return route.continue();
		await route.fulfill({ response: await route.fetch({ timeout: 0 }) });
	});
	// No CSP violation may reach the console. SvelteKit's own route announcer
	// carries an inline style (hash S8qMpv...) that cannot be avoided; it is
	// hidden by theme.css instead, so that one message is tolerated.
	const csp: string[] = [];
	page.on('console', (m) => {
		const t = m.text();
		if (t.includes('Content Security Policy') && !t.includes('sha256-S8qMpvo')) csp.push(t.slice(0, 200));
	});
	await page.goto('/');
	await expect(page).toHaveURL(/\/login/);
	await page.getByLabel('API token').fill(token);
	await page.getByRole('button', { name: 'Log in' }).click();
	await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
	await page.goto('/config/global/options');
	await expect(page.getByText('No changes')).toBeVisible();

	// Global: add domain-name (absent from the fixture).
	await page.getByRole('button', { name: '+ option' }).click();
	await page.getByLabel('New option name').fill('domain-name');
	await page.getByLabel('New option value').fill('"example.test"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText('Draft: 1 change')).toBeVisible();

	await page.getByRole('button', { name: 'Diff' }).click();
	await expect(page).toHaveURL(/\/draft\/diff/);
	await expect(page.getByText('example.test').first()).toBeVisible();

	await page.getByRole('button', { name: 'Test', exact: true }).click();
	await expect(page).toHaveURL(/\/draft\/test/);
	await expect(page.getByText('dhcpd -t passed')).toBeVisible();

	await page.getByRole('button', { name: 'Deploy', exact: true }).click();
	await expect(page).toHaveURL(/\/deploy/);
	// Deploy now stays disabled until the page's own test has passed.
	await expect(page.getByRole('button', { name: 'Deploy now' })).toBeEnabled();
	await page.getByRole('button', { name: 'Deploy now' }).click();
	await expect(page.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });

	await page.getByRole('link', { name: 'Deployments' }).first().click();
	await expect(page).toHaveURL(/\/deployments/);
	await expect(page.locator('tbody tr').first()).toContainText('applied', { ignoreCase: true });

	// Theme toggle and back.
	const toggle = page.getByRole('button', { name: 'Toggle theme' });
	const before = await toggle.textContent();
	await toggle.click();
	await expect(toggle).not.toHaveText(before ?? '');
	await expect(page.locator('html')).toHaveAttribute('data-theme', /dark|light/);
	await toggle.click();
	await expect(toggle).toHaveText(before ?? '');

	await page.getByRole('button', { name: 'Log out' }).click();
	await expect(page).toHaveURL(/\/login/);
	await page.reload();
	await expect(page).toHaveURL(/\/login/);
	expect(csp).toEqual([]);
});
