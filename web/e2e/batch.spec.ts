import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean, addToBatch, openTab } from './helpers';

// The fixture has DDNS on with static-lease updates, and S-ddns-zone is an error:
// a host inside a new subnet with no reverse zone is refused. The queued hosts
// therefore take free addresses in 192.168.30.0/24, whose zones are declared.
// Fixture: host007 owns MAC 02:00:00:00:00:03.
test('batch: test, stage, refuse a duplicate MAC, clear', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	// Queue 1: a subnet and a host in it.
	await openTab(page, 'Subnets');
	await page.getByRole('link', { name: '+ Subnet' }).click();
	await page.getByLabel('Network (CIDR)').fill('198.51.100.0/24');
	await addToBatch(page);
	await openTab(page, 'Reservations');
	await page.getByRole('link', { name: '+ Reservation' }).click();
	await page.getByLabel('Name', { exact: true }).fill('e2e-batch');
	await page.getByLabel('MAC address').fill('02:00:00:00:e2:01');
	await page.getByLabel('Fixed addresses').fill('192.168.30.101');
	await expect(page.getByLabel('Name', { exact: true })).toHaveValue('e2e-batch');
	await addToBatch(page);

	await openTab(page, 'Batch');
	await expect(page).toHaveURL(/\/batch/);
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(2);
	// Edit the host step through its own form: a new MAC, same position (#17).
	await page.getByRole('link', { name: 'Edit step 2' }).click();
	await expect(page).toHaveURL(/\/network\/reservations\/new\?step=1/);
	await expect(page.getByText('Editing batch step 2')).toBeVisible();
	await expect(page.getByLabel('Name', { exact: true })).toHaveValue('e2e-batch');
	await page.getByLabel('MAC address').fill('02:00:00:00:e2:02');
	await page.getByRole('button', { name: 'Update step' }).click();
	await expect(page).toHaveURL(/\/batch/);
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(2);
	await page.getByRole('button', { name: 'Test batch' }).click();
	await expect(page.getByText('dhcpd -t passed')).toBeVisible({ timeout: 60_000 });
	await expect(page.locator('table.steps tbody tr td:nth-child(3)').first()).not.toBeEmpty();
	await expect(page.locator('table.steps tbody tr td:nth-child(3)').nth(1)).not.toBeEmpty();
	await page.getByRole('button', { name: 'Stage batch' }).click();
	await expect(page.getByRole('heading', { name: 'Staged' })).toBeVisible();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(0);
	// One staged batch is one draft change (the brief guessed 2; the bar counts writes).
	await expect(page.getByText('Draft: 1 change')).toBeVisible();

	// A pool in the new subnet, applied straight to the draft.
	await openTab(page, 'Subnets');
	await page.getByRole('link', { name: '198.51.100.0/24' }).click();
	await expect(page).toHaveURL(/\/network\/subnets\/subnet(=|%3D)/);
	// + Pool is on the subnet's Pools tab.
	await page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: /^Pools/ }).click();
	await page.getByRole('link', { name: '+ Pool' }).click();
	await page.getByLabel('Low').fill('198.51.100.10');
	await page.getByLabel('High').fill('198.51.100.20');
	await page.getByRole('button', { name: 'Create in draft' }).click();
	await expect(page).toHaveURL(/\/network\/pools\/(?!new)/);
	await expect(page.getByText('Draft: 2 changes')).toBeVisible();
	await openTab(page, 'Subnets');
	await page.getByRole('link', { name: '198.51.100.0/24' }).click();
	// The pool is listed on the Pools tab.
	await page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: /^Pools/ }).click();
	await expect(page.getByRole('link', { name: /198\.51\.100\.10/ })).toBeVisible();

	// Refusal: a MAC already in use.
	await openTab(page, 'Reservations');
	await page.getByRole('link', { name: '+ Reservation' }).click();
	await page.getByLabel('Name', { exact: true }).fill('e2e-dup');
	await page.getByLabel('MAC address').fill('02:00:00:00:00:03');
	await page.getByLabel('Fixed addresses').fill('192.168.30.102');
	await addToBatch(page);
	await openTab(page, 'Batch');
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(1);
	await page.getByRole('button', { name: 'Stage batch' }).click();
	// The refusal is a finding (S-dup-mac) that names its step, so the page shows it in that step's row.
	await expect(page.locator('table.steps tr.bad').filter({ hasText: 'S-dup-mac' })).toBeVisible();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(1);
	await page.getByRole('button', { name: 'Clear', exact: true }).click();
	await page.getByRole('button', { name: 'Clear batch' }).click();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(0);
	expect(csp).toEqual([]);
});

test('batch: a lost answer to Stage, then Stage again, applies the batch once', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	await openTab(page, 'Reservations');
	await page.getByRole('link', { name: '+ Reservation' }).click();
	await page.getByLabel('Name', { exact: true }).fill('e2e-lost');
	await page.getByLabel('MAC address').fill('02:00:00:00:e2:03');
	await page.getByLabel('Fixed addresses').fill('192.168.30.103');
	await addToBatch(page);
	await openTab(page, 'Batch');

	// While drop is set, the next POST reaches the server and its answer is dropped.
	let drop = true;
	await page.route(/\/v1\/draft\/batch$/, async (route) => {
		if (!drop || route.request().method() !== 'POST') return route.continue();
		drop = false;
		await route.fetch();
		await route.abort();
	});
	await page.getByRole('button', { name: 'Stage batch' }).click();
	await expect(page.getByText('The answer was lost. Press "Stage batch" again')).toBeVisible();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(1);
	await page.getByRole('button', { name: 'Stage batch' }).click();
	await expect(page.getByText('This batch was already in; it was not applied a second time.')).toBeVisible();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(0);
	await expect(page.getByText('Draft: 1 change')).toBeVisible();

	// Lost again, and the draft is discarded before the retry: the steps must stay.
	await openTab(page, 'Reservations');
	await page.getByRole('link', { name: '+ Reservation' }).click();
	await page.getByLabel('Name', { exact: true }).fill('e2e-lost-discarded');
	await page.getByLabel('MAC address').fill('02:00:00:00:e2:04');
	await page.getByLabel('Fixed addresses').fill('192.168.30.104');
	await addToBatch(page);
	await openTab(page, 'Batch');
	drop = true;
	await page.getByRole('button', { name: 'Stage batch' }).click();
	await expect(page.getByText('The answer was lost. Press "Stage batch" again')).toBeVisible();
	await page.getByRole('button', { name: 'Diff' }).click();
	await expect(page).toHaveURL(/\/draft\/diff/);
	await page.getByRole('button', { name: 'Discard' }).click();
	await page.getByRole('button', { name: 'Confirm' }).click();
	await expect(page.getByText('No changes').first()).toBeVisible();
	await openTab(page, 'Batch');
	await page.getByRole('button', { name: 'Stage batch' }).click();
	await expect(page.getByText('This batch went in earlier, but the draft has changed since.')).toBeVisible();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(1);
	await expect(page.getByRole('heading', { name: 'Staged' })).toHaveCount(0);
	await page.getByRole('button', { name: 'Stage batch' }).click();
	await expect(page.getByRole('heading', { name: 'Staged' })).toBeVisible();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(0);
	await expect(page.getByText('Draft: 1 change')).toBeVisible();
	expect(csp).toEqual([]);
});
