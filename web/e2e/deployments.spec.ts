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

// Answered here, as the list above: only the pages are under test.
test('a deployment shows its changes and file, and its path leads back to the page of the list', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const ids = Array.from({ length: 60 }, (_, i) => `01a26000-0000-7000-8000-${String(60 - i).padStart(12, '0')}`);
	const item = (i: number) => ({ id: ids[i], revision_id: ids[i], status: 'applied', rendered_sha256: 'ab'.repeat(32), backup: 'dhcpd.conf.mooring-20261210T160913Z-0000', problems: [], started: '2026-12-10T16:09:13Z' });
	const same = (n: number) => ({ op: ' ', old: n, new: n, text: `# line ${n} ${'long '.repeat(n === 1 ? 80 : 1)}` });
	const lines = [
		...Array.from({ length: 40 }, (_, i) => same(i + 1)),
		{ op: '+', new: 41, text: '  fixed-address 192.168.40.25;' },
		{ op: '-', old: 41, text: '  fixed-address 192.168.40.21;' }
	];
	await page.route(/\/v1\/deployments(\?|\/01a26000|$)/, async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		const url = new URL(route.request().url());
		const [, id, sub] = /deployments(?:\/([^/]+))?(?:\/(file|diff))?$/.exec(url.pathname) ?? [];
		if (!id) {
			const limit = Number(url.searchParams.get('limit') ?? 25);
			const offset = Number(url.searchParams.get('offset') ?? 0);
			return route.fulfill({ json: { deployments: ids.slice(offset, offset + limit).map((_, i) => item(offset + i)), page: { total: 60, offset, limit } } });
		}
		if (sub === 'file') return route.fulfill({ json: { text: Array.from({ length: 200 }, (_, i) => same(i + 1).text).join('\n') + '\n', exact: true } });
		if (sub === 'diff') return route.fulfill({ json: { against: url.searchParams.get('against'), lines, added: 1, removed: 1, secret_changed: false, exact: true } });
		const i = ids.indexOf(id);
		return route.fulfill({ json: { ...item(i), older: ids[i + 1], newer: ids[i - 1] } });
	});
	const noSideways = async () => expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);

	await loginClean(page);
	await openTab(page, 'Deployments');
	await page.getByRole('button', { name: 'Next', exact: true }).click();
	await expect(page.getByText('26–50 of 60')).toBeVisible();
	await page.locator(`main a[href*="${ids[30]}/details"]`).click();
	const nav = page.getByRole('navigation', { name: 'Tabs', exact: true });
	await nav.getByRole('link', { name: 'Changes', exact: true }).click();
	const win = page.getByRole('region', { name: 'Changes in dhcpd.conf' });
	await expect(win.locator('.row.remove .sign')).toHaveText('-');
	await expect(win.locator('.row.add .sign')).toHaveText('+');
	await expect(win.locator('.row.remove mark')).toHaveText('21');
	await expect(win.locator('.row.add mark')).toHaveText('25');
	await expect(win).toContainText('unchanged lines');
	await noSideways();

	await page.getByLabel('Whole file, changes highlighted').check();
	await expect(page).toHaveURL(/show=all/);
	await expect(win.locator('.row')).toHaveCount(42);
	await page.getByRole('button', { name: 'Next change' }).click();
	// the mark, not the row: a row is as wide as the longest line
	await expect(win.locator('.row.remove mark')).toBeInViewport({ ratio: 1 });
	await noSideways();

	await nav.getByRole('link', { name: 'File', exact: true }).click();
	const file = page.getByRole('region', { name: 'dhcpd.conf of this deployment' });
	await expect(file.locator('.row')).toHaveCount(200);
	await page.getByRole('searchbox', { name: 'Find in file' }).fill('line 150');
	await expect(page.getByText('1 of 1', { exact: true })).toBeVisible();
	// the window scrolled to the hit, not the page
	await expect.poll(() => file.evaluate((e) => e.scrollTop)).toBeGreaterThan(0);
	await expect(file.locator('mark.current')).toBeInViewport();
	await noSideways();

	await page.getByRole('link', { name: 'newer ›' }).click();
	await expect(page).toHaveURL(new RegExp(`${ids[29]}/file`));
	await noSideways();
	await page.getByRole('navigation', { name: 'Path' }).getByRole('link', { name: 'Deployments' }).click();
	await expect(page.getByText('26–50 of 60')).toBeVisible();
	await noSideways();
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
	test.setTimeout(300_000); // four or five restarts of dhcpd
	const note = 'e2e before the change';
	await routeDeploy(page);
	// as routeDeploy: the restores restart dhcpd too
	await page.route('**/v1/deployments/*/restore', async (route) => route.fulfill({ response: await route.fetch({ timeout: 0 }) }));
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
	const second = readLive();

	await openTab(page, 'Deployments');
	await page.locator('main tbody a[href*="/details"]').first().click();
	await expect(page).toHaveURL(/\/details/);
	const secondPage = page.url();
	await page.getByRole('navigation', { name: 'Tabs', exact: true }).getByRole('link', { name: 'Changes' }).click();
	const changes = page.getByRole('region', { name: 'Changes in dhcpd.conf' });
	await expect(changes.locator('.row.remove', { hasText: 'domain-name "first.example.test"' }).locator('mark')).toHaveText('first');
	await expect(changes.locator('.row.add', { hasText: 'domain-name "second.example.test"' }).locator('mark')).toHaveText('second');

	await openTab(page, 'Deployments');
	await expect(row).not.toContainText('current');
	await row.getByRole('button', { name: 'Restore' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.locator('tbody tr')).toHaveCount(7);
	await expect(dialog).toContainText('dhcpd restarts.');
	await dialog.getByRole('button', { name: 'Restore' }).click();
	await expect(preserved.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });
	expect(readLive()).toBe(first);

	// An earlier deployment, restored from its title line, brings its file back.
	await page.goto(secondPage);
	await page.getByRole('button', { name: 'Restore', exact: true }).click();
	await page.getByRole('button', { name: 'Confirm' }).click();
	await expect(page.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });
	expect(readLive()).toBe(second);

	await openTab(page, 'Deployments');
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
