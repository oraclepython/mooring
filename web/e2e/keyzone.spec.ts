import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean, addToBatch, openTab } from './helpers';

const SECRET = 'ZXhhbXBsZS1vbmx5'; // example only, not a real key

// A key and the zone that uses it go into one batch; the key's secret stays in this tab's memory.
test('batch: a key and its zone, the secret never stored', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	// The key, with its secret. Client-side navigation only: a reload would lose the held secret.
	await openTab(page, 'Keys');
	await page.getByRole('link', { name: 'New key' }).click();
	await expect(page.getByRole('heading', { name: 'New key', level: 1 })).toBeVisible(); // the list has a Name filter of its own
	await page.getByLabel('Name', { exact: true }).fill('e2e-key');
	await page.getByLabel('Secret').fill(SECRET);
	await addToBatch(page);
	await expect(page.getByLabel('Secret')).toHaveValue('');

	// The zone, using the key that is only in the batch.
	await openTab(page, 'Zones');
	await page.getByRole('link', { name: 'New zone' }).click();
	await expect(page.getByRole('heading', { name: 'New zone', level: 1 })).toBeVisible(); // the list has a Name filter of its own
	await page.getByLabel('Name', { exact: true }).fill('e2e.example.test');
	await page.getByLabel('Primary').fill('192.0.2.53');
	await page.getByLabel('Key').selectOption({ label: 'e2e-key (in the batch)' });
	await expect(page.getByRole('button', { name: 'Create in draft' })).toBeDisabled();
	await addToBatch(page);

	await openTab(page, 'Batch');
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(2);
	await expect(page.getByText('with a secret, kept in this tab only')).toBeVisible();
	await page.getByRole('button', { name: 'Test batch' }).click();
	await expect(page.getByText('dhcpd -t passed')).toBeVisible({ timeout: 60_000 });

	// The secret is in no storage.
	const stored = await page.evaluate(() => JSON.stringify(localStorage) + JSON.stringify(sessionStorage));
	expect(stored).not.toContain(SECRET);

	// A reload loses it: the step says so.
	await page.reload();
	await expect(page.getByRole('alert').filter({ hasText: 'secret not kept' })).toBeVisible();

	await page.getByRole('button', { name: 'Clear', exact: true }).click();
	await page.getByRole('button', { name: 'Clear batch' }).click();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(0);
	expect(csp).toEqual([]);
});
