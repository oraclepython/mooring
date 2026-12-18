import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean } from './helpers';

// Fixture host: host001. The Network lists filter only on Apply.
test('network: tabs, filter applied on Apply, chip, pager, leases', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	await page.getByRole('navigation', { name: 'Areas' }).getByRole('link', { name: 'Network' }).click();
	await expect(page).toHaveURL(/\/network\/subnets/);
	await page.getByRole('link', { name: 'Reservations', exact: true }).click();
	await expect(page).toHaveURL(/\/network\/reservations/);
	await expect(page.getByRole('link', { name: 'host001', exact: true })).toBeVisible();
	const total = await page.locator('tbody tr').count();
	expect(total).toBeGreaterThan(1);
	await expect(page.getByText(/of \d+/).first()).toBeVisible();

	await page.getByLabel('Name, MAC or address').fill('host001');
	await expect(page.getByText('not applied')).toBeVisible();
	await expect(page.locator('tbody tr')).toHaveCount(total);
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page).toHaveURL(/q=host001/);
	await expect(page.locator('tbody tr')).toHaveCount(1);
	await expect(page.getByRole('link', { name: 'host001', exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: /Remove filter/ })).toBeVisible();

	await page.getByRole('button', { name: /Remove filter/ }).click();
	await expect(page).not.toHaveURL(/q=/);
	await expect(page.locator('tbody tr')).toHaveCount(total);
	await expect(page.getByText(/of \d+/).first()).toBeVisible();

	await page.getByRole('link', { name: 'Leases', exact: true }).click();
	await expect(page).toHaveURL(/\/network\/leases/);
	await expect(page.getByRole('heading', { name: 'Leases' })).toBeVisible();
	await expect(page.getByRole('main').getByRole('alert')).toHaveCount(0);
	expect(csp).toEqual([]);
});

// Leg 17e: export link on a list page, and the old Events URL.
test('export link follows the filter; /events moved', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await loginClean(page);
	await page.goto('/network/reservations?q=host001');
	const href = await page.getByRole('link', { name: 'Export CSV' }).getAttribute('href');
	expect(href).toBe('/api/v1/reservations/export?format=csv&q=host001');
	const res = await page.request.get(href!);
	expect(res.status()).toBe(200);
	expect(res.headers()['content-type']).toContain('text/csv');
	await page.goto('/events');
	await expect(page).toHaveURL(/\/monitoring\/events/);
});
