import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean, openTab } from './helpers';

// Leg 17d: the asynchronous deploy console. One small change, test, deploy; the
// five steps tick, the result shows, the live log pane and /monitoring/log have
// lines, and the header names the instance.
test('deploy console: steps, result, live log, log page, instance label', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	await openTab(page, 'Reservations');
	await page.getByLabel('Name, MAC or address').fill('host001');
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page.locator('tbody tr')).toHaveCount(1);
	await page.getByRole('link', { name: 'host001', exact: true }).click();
	await expect(page).toHaveURL(/\/network\/reservations\/host=[0-9a-f-]+\/general$/);
	await page.getByLabel('Fixed addresses').fill('192.168.30.102');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText('Draft: 1 change')).toBeVisible();

	await page.getByRole('button', { name: 'Test', exact: true }).click();
	await expect(page).toHaveURL(/\/draft\/test/);
	await expect(page.getByText('dhcpd -t passed')).toBeVisible({ timeout: 60_000 });
	await page.getByRole('button', { name: 'Deploy', exact: true }).click();
	await expect(page).toHaveURL(/\/deploy/);
	await expect(page.getByRole('button', { name: 'Deploy now' })).toBeEnabled();
	await page.getByRole('button', { name: 'Deploy now' }).click();

	const steps = page.getByRole('list', { name: 'Steps' });
	for (const s of ['test', 'backup', 'install', 'restart', 'wait-ready']) {
		await expect(steps.locator('li.ok').filter({ hasText: s }).first()).toContainText('✓', { timeout: 60_000 });
	}
	await expect(page.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });
	await expect(page.getByRole('log', { name: 'Live log' }).locator('div', { hasText: /\S/ }).first()).toBeVisible({ timeout: 30_000 });

	await page.goto('/monitoring/log');
	await expect(page.locator('table tbody tr').first()).toBeVisible({ timeout: 30_000 });
	await expect(page.locator('header .instance')).not.toBeEmpty();
	expect(csp).toEqual([]);
});
