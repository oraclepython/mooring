import { test, expect } from '@playwright/test';
import { token, routeDeploy, watchCsp, loginClean, openTab, addToBatch, section } from './helpers';

// Fixture host: host001. 192.168.30.100 and .99 are free (the spec takes whichever is not deployed yet, so it can run twice on one stack), outside the pool, and its reverse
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
	const before = await page.getByLabel('Fixed addresses').inputValue();
	// A refused edit first: 198.51.100.x is in no declared subnet, so S-host-outside refuses it (no such subnet)
	// and the page must show the finding, not just "Unprocessable Entity".
	await page.getByLabel('Fixed addresses').fill('198.51.100.7');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByRole('alert').filter({ hasText: 'S-host-outside' })).toBeVisible();
	// A reused stack already has .100 deployed: take the other free address, so there is always a change.
	const free = before.includes('192.168.30.100') ? '192.168.30.99' : '192.168.30.100';
	await page.getByLabel('Fixed addresses').fill(free);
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

// Issue #206: "Reservations" in the crumb leads back to the list the user started from, also after Add to batch.
test('reservations: the crumb returns to the subnet, or to the overall list', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);
	const crumb = page.locator('nav.crumb');

	await openTab(page, 'Subnets');
	await page.getByRole('link', { name: /^192\.168\.30\.0/ }).first().click();
	await section(page, 'Reservations').click();
	await page.getByRole('link', { name: 'host001', exact: true }).click();
	await expect(crumb).toContainText('host001');
	await page.getByLabel('Fixed addresses').fill('192.168.30.98');
	await addToBatch(page);
	await section(page, 'Leases').click();
	await expect(page).toHaveURL(/\/leases\?from=subnet=/);
	await expect(crumb).toHaveText(/Subnets\s*›\s*192\.168\.30\.0\/24\s*›\s*Reservations\s*›\s*host001/);
	await crumb.getByRole('link', { name: 'Reservations' }).click();
	await expect(page).toHaveURL(/\/network\/subnets\/subnet=[0-9a-f-]+\/reservations$/);
	await page.evaluate(() => localStorage.removeItem('mooring-batch-v2'));

	await openTab(page, 'Reservations');
	await page.getByRole('link', { name: 'host001', exact: true }).click();
	await expect(crumb).toHaveText(/^\s*Reservations\s*›\s*host001/);
	await crumb.getByRole('link', { name: 'Reservations' }).click();
	await expect(page).toHaveURL(/\/network\/reservations$/);
	expect(csp).toEqual([]);
});
