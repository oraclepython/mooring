import { test, expect, type Page } from '@playwright/test';
import { loginClean, openTab, readLive, routeDeploy, token } from './helpers';

// The list is answered here: 26 real deployments would restart dhcpd 26 times.
test('the deployments list is paged and the page survives a reload', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const all = Array.from({ length: 26 }, (_, i) => {
		const n = String(26 - i).padStart(12, '0');
		return { id: `01a26000-0000-7000-8000-${n}`, revision_id: `01a26000-0000-7000-9000-${n}`, status: 'applied', rendered_sha256: 'ab'.repeat(32), backup: `dhcpd.conf.mooring-20261210T160913Z-${n.slice(-8)}`, problems: [], started: '2026-12-10T16:09:13Z' };
	});
	await page.route(/\/v1\/deployments(\?|$)/, async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		const q = new URL(route.request().url()).searchParams;
		const limit = Number(q.get('limit') ?? 26);
		const offset = Number(q.get('offset') ?? 0);
		await route.fulfill({ json: { deployments: all.slice(offset, offset + limit), page: { total: 26, offset, limit } } });
	});
	await loginClean(page);
	await openTab(page, 'Deployments');
	const rows = page.locator('main tbody tr');
	await expect(rows).toHaveCount(25);
	await expect(page.getByText('1–25 of 26')).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
	await page.getByRole('button', { name: 'Next' }).click();
	await expect(rows).toHaveCount(1);
	await expect(page).toHaveURL(/offset=25/);
	await page.reload();
	await expect(page.getByText('26–26 of 26')).toBeVisible();
	await expect(rows).toHaveCount(1);
});

/** deploy tests and deploys the draft, as an operator does from the draft bar. */
async function deploy(page: Page) {
	await page.getByRole('button', { name: 'Diff' }).click();
	await page.getByRole('button', { name: 'Test', exact: true }).click();
	await expect(page.getByText('dhcpd -t passed')).toBeVisible();
	await page.getByRole('button', { name: 'Deploy', exact: true }).click();
	await page.getByRole('button', { name: 'Deploy now' }).click();
	await expect(page.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });
}

test('a preserved copy brings back the state it was taken of', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	test.setTimeout(240_000); // three or four restarts of dhcpd
	const note = 'e2e before the change';
	await routeDeploy(page);
	// as routeDeploy: the restore restarts dhcpd too
	await page.route('**/v1/preserved/*/restore', async (route) => route.fulfill({ response: await route.fetch({ timeout: 0 }) }));
	await loginClean(page);

	// A first state that Mooring rendered itself: a restore installs a rendering,
	// and the imported file is not one.
	await page.goto('/config/global/other');
	await page.getByRole('button', { name: '+ option' }).click();
	await page.getByLabel('New option name').fill('domain-name');
	await page.getByLabel('New option value').fill('"first.example.test"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText('Draft: 1 change')).toBeVisible();
	await deploy(page);
	const first = readLive();

	await openTab(page, 'Deployments');
	const preserved = page.locator('section.preserved');
	await preserved.getByRole('button', { name: 'Preserve current deployment' }).click();
	await preserved.getByLabel('Note').fill(note);
	await preserved.getByRole('button', { name: 'Preserve', exact: true }).click();
	await expect(preserved.getByText('Preserved.', { exact: true })).toBeVisible({ timeout: 60_000 });
	const row = preserved.locator('tbody tr', { hasText: note });
	await expect(row).toContainText('intact');
	await expect(row).toContainText('current');
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);

	await page.goto('/config/global/other');
	await page.getByRole('button', { name: 'Edit dhcp.domain-name', exact: true }).click();
	await page.getByLabel('Value of dhcp.domain-name', { exact: true }).fill('"second.example.test"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText('Draft: 1 change')).toBeVisible();
	await deploy(page);
	expect(readLive()).toContain('second.example.test');

	await openTab(page, 'Deployments');
	await expect(row).not.toContainText('current');
	await row.getByRole('button', { name: 'Restore' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.locator('tbody tr')).toHaveCount(7);
	await expect(dialog).toContainText('dhcpd restarts.');
	await dialog.getByRole('button', { name: 'Restore' }).click();
	await expect(preserved.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });
	expect(readLive()).toBe(first);

	await row.getByRole('button', { name: 'Delete' }).click();
	await dialog.getByLabel('Type the note to confirm').fill(note);
	await dialog.getByRole('button', { name: 'Delete' }).click();
	await expect(preserved.getByText('Nothing preserved yet.')).toBeVisible();

	// Leave the stack as found: the other specs expect no domain-name.
	await page.goto('/config/global/other');
	await page.getByRole('button', { name: 'Delete dhcp.domain-name', exact: true }).click();
	await dialog.getByRole('button', { name: 'Delete' }).click();
	await expect(page.getByText('Draft: 1 change')).toBeVisible();
	await deploy(page);
	expect(readLive()).not.toContain('example.test');
});

test('clean up now says what it removes, and a removed deployment has its page', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await loginClean(page);
	await openTab(page, 'Deployments');
	const cleanup = page.locator('section.cleanup');
	const button = cleanup.getByRole('button', { name: 'Clean up now' });

	// The real API: the deployments of this stack are new, none is due.
	await button.click();
	await expect(cleanup.getByText('Nothing to clean up.')).toBeVisible();

	// Answered here: making a deployment old needs the server's clock.
	await page.route(/\/v1\/deployments\/retention/, (route) =>
		route.fulfill({ json: { would_remove: 2, oldest: '2026-01-03T10:00:00Z', days: 90, keep: 10, max_months: 12 } })
	);
	await page.route('**/v1/deployments/cleanup', (route) => route.fulfill({ json: { removed: 2, failed: [] } }));
	await button.click();
	const dialog = page.getByRole('dialog');
	await expect(dialog).toContainText('Remove 2 deployments and their backup files?');
	const reread = page.waitForRequest((r) => r.method() === 'GET' && /\/v1\/deployments\?/.test(r.url()));
	await dialog.getByRole('button', { name: 'Clean up' }).click();
	await expect(cleanup.getByText('Removed 2.')).toBeVisible();
	await reread;
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);

	await page.goto('/operations/deployments/01a26000-0000-7000-8000-ffffffffffff');
	await expect(page.getByText('Removed by retention, or never existed.')).toBeVisible();
	await expect(page.getByRole('link', { name: 'All deployments' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Restore' })).toHaveCount(0);
});
