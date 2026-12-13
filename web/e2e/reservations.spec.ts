import { test, expect } from '@playwright/test';
import { token, routeDeploy, watchCsp, loginClean, openTab } from './helpers';

// Fixture host: host001. 192.168.30.100 is free, outside the pool, and its reverse
// and forward names are under declared zones (a 172.31.250.x address would trip
// S-ddns-zone, an error).
test('reservations: filter, edit fixed address, test, deploy', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await routeDeploy(page);
	const csp = watchCsp(page);
	await loginClean(page);

	await openTab(page, 'Reservations');
	await page.getByLabel('Name, MAC or address').fill('host001');
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page.locator('tbody tr')).toHaveCount(1);
	await page.getByRole('link', { name: 'host001', exact: true }).click();
	await expect(page).toHaveURL(/\/network\/reservations\/host=[0-9a-f-]+\/general$/);
	// A refused edit first: 198.51.100.x is in no declared subnet, so S-host-outside refuses it (no such subnet)
	// and the page must show the finding, not just "Unprocessable Entity".
	await page.getByLabel('Fixed addresses').fill('198.51.100.7');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByRole('alert').filter({ hasText: 'S-host-outside' })).toBeVisible();
	await page.getByLabel('Fixed addresses').fill('192.168.30.100');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText('Draft: 1 change')).toBeVisible();

	await page.getByRole('button', { name: 'Test', exact: true }).click();
	await expect(page).toHaveURL(/\/draft\/test/);
	await expect(page.getByText('dhcpd -t passed')).toBeVisible();
	await page.getByRole('button', { name: 'Deploy', exact: true }).click();
	await expect(page).toHaveURL(/\/deploy/);
	await expect(page.getByRole('button', { name: 'Deploy now' })).toBeEnabled();
	await page.getByRole('button', { name: 'Deploy now' }).click();
	await expect(page.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });
	expect(csp).toEqual([]);
});
