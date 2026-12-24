import { test, expect } from '@playwright/test';
import { token, loginClean, handEdit, restoreLive, addToBatch, openTab } from './helpers';

test.afterEach(async () => {
	await restoreLive();
});

test('drift: a hand edit shows the red band and re-tests the batch', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await loginClean(page);

	await openTab(page, 'Subnets');
	await page.getByRole('link', { name: '+ Subnet' }).click();
	await page.getByLabel('Network (CIDR)').fill('198.51.100.0/24');
	await addToBatch(page);
	await openTab(page, 'Batch');
	await expect(page).toHaveURL(/\/batch/);

	const rerun = page.waitForResponse(
		(r) => new URL(r.url()).pathname === '/api/v1/draft/batch' && r.url().includes('dry_run=true') && r.request().method() === 'POST',
		{ timeout: 10_000 }
	);
	await handEdit();
	await expect(page.getByText(/dhcpd\.conf changed on ns10 at \d\d:\d\d [A-Z]\S*, not by Mooring/)).toBeVisible({ timeout: 10_000 });
	await rerun;
	await expect(page.getByRole('link', { name: 'Reconcile' })).toBeVisible();
	// Leave the queue empty for the specs that share this stack.
	await page.getByRole('button', { name: 'Clear', exact: true }).click();
	await page.getByRole('button', { name: 'Clear batch' }).click();
});
