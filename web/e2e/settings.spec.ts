import { test, expect, type Page } from '@playwright/test';
import { token, watchCsp, loginClean, openTab, section, handEdit, restoreLive } from './helpers';

// Leg 17c1 acceptance: Settings › DHCP server (typed edit with its impact note)
// and the "set by hand" marks after a hand edit has been reconciled.

async function reconcile(page: Page) {
	await page.goto('/drift');
	await page.getByRole('button', { name: 'Reconcile' }).click();
	await page.getByRole('button', { name: 'Confirm' }).click();
	await expect(page.getByText('Recorded: the live file is the new base.')).toBeVisible({ timeout: 15_000 });
	await page.goto('/drift');
	await expect(page.getByText('No drift')).toBeVisible({ timeout: 15_000 });
}

test('settings: DHCP server typed edit with its impact note', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	await page.getByRole('navigation', { name: 'Areas' }).getByRole('link', { name: 'Settings' }).click();
	await page.getByRole('navigation', { name: 'Tabs' }).getByRole('link', { name: 'DHCP server' }).click();
	await expect(page).toHaveURL(/\/settings\/dhcp\/server$/);

	await section(page, 'Leases').click();
	const row = page.locator('li').filter({ has: page.locator('code.name', { hasText: /^default-lease-time$/ }) });
	await expect(row).toBeVisible();
	await expect(row.locator('p.impact')).toHaveText(/^(Takes effect for|Overridden for|No pool or reservation)/);

	await row.getByRole('button', { name: /^Edit statement default-lease-time/ }).click();
	await page.getByLabel('Statement default-lease-time', { exact: true }).fill('2');
	await page.getByLabel('Statement default-lease-time unit').selectOption('hours');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(row.locator('code.mono')).toHaveText('7200');
	await expect(page.getByText('No changes').first()).toBeHidden();

	await page.getByRole('button', { name: 'Diff' }).click();
	await expect(page).toHaveURL(/\/draft\/diff/);
	await expect(page.locator('main')).toContainText('default-lease-time 7200');
	await page.getByRole('button', { name: 'Discard' }).click();
	await page.getByRole('button', { name: 'Confirm' }).click();
	await expect(page.getByText('No changes').first()).toBeVisible();
	expect(csp).toEqual([]);
});

test('set by hand: a reconciled hand edit is marked in the list and on the page', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await loginClean(page);
	try {
		await handEdit();
		await reconcile(page);

		await openTab(page, 'Reservations');
		await page.getByLabel('Origin').selectOption({ label: 'Set by hand' });
		await page.getByRole('button', { name: 'Apply' }).click();
		const row = page.getByRole('row').filter({ hasText: 'e2e-ui-hand' });
		await expect(row).toBeVisible();
		await expect(row).toContainText('set by hand');

		await row.getByRole('link', { name: 'e2e-ui-hand' }).click();
		const chip = page.getByRole('link', { name: 'set by hand' });
		await expect(chip).toBeVisible();
		await expect(chip).toHaveAttribute('href', /\/history$/);
	} finally {
		await restoreLive();
		await reconcile(page);
	}
});
