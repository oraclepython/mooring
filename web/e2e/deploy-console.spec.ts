import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean, addToBatch, openTab } from './helpers';

// Leg 17d: the asynchronous deploy console. One small change, test, deploy; the
// five steps tick, the result shows, the live log pane and /monitoring/log have
// lines, and the header names the instance.
test('deploy console: steps, result, live log, log page, instance label', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	await openTab(page, 'Reservations');
	await page.getByLabel('Name, MAC or address').fill('host001');
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page.locator('tbody tr')).toHaveCount(1);
	await page.getByRole('link', { name: 'host001', exact: true }).click();
	await expect(page).toHaveURL(/\/network\/reservations\/host=[0-9a-f-]+\/general$/);
	await page.getByLabel('Fixed addresses').fill('192.168.30.102');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText('Draft: 1 change')).toBeVisible();

	await page.getByRole('button', { name: 'Test', exact: true }).click();
	await expect(page).toHaveURL(/\/draft\/test/);
	await expect(page.getByText('dhcpd -t passed')).toBeVisible({ timeout: 60_000 });
	await page.getByRole('button', { name: 'Deploy', exact: true }).click();
	await expect(page).toHaveURL(/\/deploy/);
	await expect(page.getByRole('button', { name: 'Deploy now' })).toBeEnabled();
	await page.getByRole('button', { name: 'Deploy now' }).click();

	const steps = page.getByRole('list', { name: 'Steps' });
	for (const s of ['test', 'backup', 'install', 'restart', 'wait-ready']) {
		await expect(steps.locator('li.ok').filter({ hasText: s }).first()).toContainText('✓', { timeout: 60_000 });
	}
	await expect(page.getByText('Applied', { exact: true })).toBeVisible({ timeout: 60_000 });
	await expect(page.getByRole('log', { name: 'Live log' }).locator('div', { hasText: /\S/ }).first()).toBeVisible({ timeout: 30_000 });

	await page.goto('/monitoring/log');
	await expect(page.locator('table tbody tr').first()).toBeVisible({ timeout: 30_000 });
	await expect(page.locator('header .instance')).not.toBeEmpty();
	expect(csp).toEqual([]);
});

// Issue 201: a second change in the same tab, never reloading: batch, stage, deploy. The Deploy page
// shows the new draft, not the last result, and an open page follows a draft that another tab moves.
test('deploy twice in one tab without a reload; an open Deploy page follows the draft', async ({ page, context }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	test.setTimeout(240_000);
	await loginClean(page);
	const stage = async (p: typeof page, ip: string) => {
		await openTab(p, 'Reservations');
		await p.getByLabel('Name, MAC or address').fill('host001');
		await p.getByRole('button', { name: 'Apply' }).click();
		await expect(p.locator('tbody tr')).toHaveCount(1);
		await p.getByRole('link', { name: 'host001', exact: true }).click();
		await p.getByLabel('Fixed addresses').fill(ip);
		await addToBatch(p);
		await openTab(p, 'Batch');
		await p.getByRole('button', { name: 'Stage batch' }).click();
		await expect(p.getByRole('heading', { name: 'Staged' })).toBeVisible();
	};
	const deployNow = page.getByRole('button', { name: 'Deploy now' });
	const applied = page.getByText('Applied', { exact: true });

	await stage(page, '192.168.30.103');
	await page.getByRole('button', { name: 'Review and deploy' }).click();
	await expect(page.locator('main')).toContainText('192.168.30.103');
	await expect(deployNow).toBeEnabled({ timeout: 60_000 });
	await deployNow.click();
	await expect(applied).toBeVisible({ timeout: 60_000 });

	await stage(page, '192.168.30.104');
	await page.getByRole('button', { name: 'Deploy', exact: true }).click();
	await expect(page.locator('main')).toContainText('192.168.30.104');
	await expect(applied).toHaveCount(0);
	await expect(deployNow).toBeEnabled({ timeout: 60_000 });

	const other = await context.newPage();
	await other.goto('/');
	await stage(other, '192.168.30.105');
	await expect(page.locator('main')).toContainText('192.168.30.105', { timeout: 15_000 });
	await expect(page.getByText('The draft changed while this page was open')).toBeVisible();
	await other.close();

	await expect(deployNow).toBeEnabled({ timeout: 60_000 });
	await deployNow.click();
	await expect(applied).toBeVisible({ timeout: 60_000 });
	await page.getByRole('button', { name: 'Toggle theme' }).click(); // still the live page
	await expect(applied).toBeVisible();
	await openTab(page, 'Batch');
	await openTab(page, 'Deploy');
	await expect(page.getByText('Nothing to deploy')).toBeVisible();
});
