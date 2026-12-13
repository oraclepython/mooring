import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean, openTab, section, addListOption, addDuration } from './helpers';

// Leg 17b acceptance: an option and a statement set through the typed fields on a
// host and on a subnet, sent as items / name+value, joined by the backend.
test('typed options and statements on a host and a subnet', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	await openTab(page, 'Reservations');
	await page.getByLabel('Name, MAC or address').fill('host001');
	await page.getByRole('button', { name: 'Apply' }).click();
	await page.getByRole('link', { name: 'host001', exact: true }).click();
	await expect(page).toHaveURL(/\/network\/reservations\/host=[0-9a-f-]+\/general$/);
	await addListOption(page, 'domain-name-servers', ['192.168.30.53', '192.168.30.54']);
	await expect(page).toHaveURL(/\/options$/);
	await addDuration(page, 'default-lease-time', '1', 'hours');
	await expect(page.getByText('3600').first()).toBeVisible();

	await openTab(page, 'Subnets');
	await page.getByRole('link', { name: '172.31.250.0/24' }).click();
	await expect(page).toHaveURL(/\/network\/subnets\/subnet=[0-9a-f-]+\/general$/);
	await addListOption(page, 'ntp-servers', ['192.168.30.1']);
	await addDuration(page, 'min-lease-time', '2', 'hours');
	await expect(page.getByText('7200').first()).toBeVisible();

	await page.goto('/draft/diff');
	const diff = page.locator('main');
	await expect(diff).toContainText('option domain-name-servers 192.168.30.53, 192.168.30.54');
	await expect(diff).toContainText('default-lease-time 3600');
	await expect(diff).toContainText('option ntp-servers 192.168.30.1');
	await expect(diff).toContainText('min-lease-time 7200');

	// Old URLs land on the new tabs.
	await page.goto('/global');
	await expect(page).toHaveURL(/\/config\/global\/options$/);
	expect(csp).toEqual([]);
});
