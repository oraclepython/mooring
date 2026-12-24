import { test, expect } from '@playwright/test';
import { loginClean, openTab, token } from './helpers';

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
