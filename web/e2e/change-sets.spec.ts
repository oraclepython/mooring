import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean, addToBatch, openTab } from './helpers';

// Leg 31: a batch is staged and deployed as one operation, followed on its own page and listed under Activity.
// The stack has no DNS server, so the reservation has no fixed address: with no DNS record to wait for, the change set ends.
test('change set: stage and deploy, done, the deployment, an empty draft, Activity', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	test.setTimeout(240_000);
	const csp = watchCsp(page);
	await loginClean(page);

	await openTab(page, 'Reservations');
	await page.getByRole('link', { name: '+ Reservation' }).click();
	await page.getByLabel('Name', { exact: true }).fill('e2e-changeset');
	await page.getByLabel('MAC address').fill('02:00:00:00:e2:30');
	await addToBatch(page);
	await openTab(page, 'Batch');
	await page.getByRole('button', { name: 'Stage and deploy' }).click();
	const dialog = page.getByRole('dialog', { name: 'Stage these 1 steps and deploy them now? dhcpd restarts.' });
	await dialog.getByRole('button', { name: 'Stage and deploy' }).click();

	await expect(page).toHaveURL(/\/operations\/activity\/[^/?]+$/);
	await expect(page.getByRole('heading', { level: 1, name: 'Change set of 1 step' })).toBeVisible();
	await expect(page.locator('main .chip')).toHaveText('Done', { timeout: 120_000 });
	await expect(page.getByRole('list', { name: 'Stages' }).getByRole('listitem')).toHaveText([/Staged: done/, /Deployed: done/, /DNS records: done/]);
	const operation = page.url();

	await page.getByRole('link', { name: 'Deployment', exact: true }).click();
	await expect(page).toHaveURL(/\/operations\/deployments\/[^/]+\/details/);
	await expect(page.getByRole('heading', { level: 1 })).toContainText('Deployment of');
	await expect(page.locator('main .chip')).toHaveText('applied');
	await expect(page.getByText('No changes').first()).toBeVisible();
	await openTab(page, 'Batch');
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(0);

	await openTab(page, 'Activity');
	const row = page.locator('tbody tr').filter({ hasText: 'Change set of 1 step' }).first();
	await expect(row).toContainText('Done');
	await row.getByRole('link').click();
	await expect(page).toHaveURL(operation);
	expect(csp).toEqual([]);
});
