import { test, expect, type Page } from '@playwright/test';
import { token, watchCsp, loginClean, section } from './helpers';

// Leg 17c2 acceptance: Settings › Mooring and Account. Settings are global
// server state, so every test puts back what it changed (afterEach).

const auth = () => ({ Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' });

async function restore(page: Page) {
	const g = await page.request.get('/api/v1/settings/mooring', { headers: auth() });
	const etag = g.headers()['etag'];
	await page.request.patch('/api/v1/settings/mooring', {
		headers: { ...auth(), 'If-Match': etag },
		data: { page_size: 25, impact_notes: true, dns_writes: false }
	});
}

test.afterEach(async ({ page }) => {
	if (token === '') return;
	await restore(page);
});

async function openMooring(page: Page, name: string) {
	await page.getByRole('navigation', { name: 'Areas' }).getByRole('link', { name: 'Settings' }).click();
	await page.getByRole('navigation', { name: 'Tabs' }).getByRole('link', { name: 'Mooring' }).click();
	await expect(page).toHaveURL(/\/settings\/mooring\//);
	await section(page, name).click();
}

test('settings: Mooring page size', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);
	await openMooring(page, 'Interface');
	await page.getByLabel('Default page size').selectOption('10');
	await page.getByRole('button', { name: 'Check' }).click();
	await expect(page.getByText('Checked, nothing stored.')).toBeVisible();
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByText('Saved.')).toBeVisible();
	await expect(page.locator('.field').filter({ hasText: 'Default page size' }).locator('.chip')).toHaveText('saved');

	await page.goto('/network/reservations');
	await expect(page.getByLabel('Per page')).toHaveValue('10');
	// The list reads once before the settings are there; wait for the read with their page size.
	await expect(async () => {
		const n = await page.getByRole('row').count();
		expect(n).toBeGreaterThan(1);
		expect(n).toBeLessThanOrEqual(11); // header + at most 10
	}).toPass({ timeout: 10_000 });
	expect(csp).toEqual([]);
});

test('settings: impact notes switch', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);
	const dhcpLeases = async () => {
		await page.goto('/settings/dhcp/server');
		await section(page, 'Leases').click();
		await expect(page.locator('li').filter({ has: page.locator('code.name', { hasText: /^default-lease-time$/ }) })).toBeVisible();
	};

	await openMooring(page, 'Interface');
	await page.getByLabel('Impact notes').uncheck();
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByText('Saved.')).toBeVisible();
	await dhcpLeases();
	await expect(page.locator('p.impact')).toHaveCount(0);

	await openMooring(page, 'Interface');
	await page.getByLabel('Impact notes').check();
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByText('Saved.')).toBeVisible();
	await dhcpLeases();
	await expect(page.locator('p.impact').first()).toBeVisible();
	expect(csp).toEqual([]);
});

test('settings: DNS writes need a confirmation', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);
	await openMooring(page, 'Lifecycle & DNS clean-up');
	const box = page.getByLabel('DNS writes');
	await expect(box).not.toBeChecked();
	await box.check();
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByText('Turn on DNS writes?')).toBeVisible();
	await page.getByRole('button', { name: 'Cancel' }).click();
	await expect(page.getByText('Turn on DNS writes?')).toBeHidden();
	await page.reload();
	await expect(page.getByLabel('DNS writes')).not.toBeChecked();
	expect(csp).toEqual([]);
});

test('settings: host-managed and account', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);
	await openMooring(page, 'Host-managed');
	const row = page.getByRole('row').filter({ hasText: 'data_dir' });
	await expect(row).toBeVisible();
	await expect(row).toContainText('MOORING_DATA');

	await page.getByRole('navigation', { name: 'Tabs' }).getByRole('link', { name: 'Account' }).click();
	await expect(page).toHaveURL(/\/settings\/account/);
	await expect(page.getByText('this session').first()).toBeVisible();
	expect(csp).toEqual([]);
});
