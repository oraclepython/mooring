import { test, expect } from '@playwright/test';
import { token, watchCsp, loginClean, openTab, section, addListOption, addDuration, rowsLineUp } from './helpers';

// Leg 17b2 acceptance: groups, classes, subclasses and failover peers through the real API.
test('DHCP config entity pages', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	const csp = watchCsp(page);
	await loginClean(page);

	// Group
	await openTab(page, 'Groups');
	await page.getByRole('link', { name: 'New group' }).click();
	await expect(page.getByRole('heading', { name: 'New group', level: 1 })).toBeVisible();
	await page.getByLabel('Name', { exact: true }).fill('e2e-group');
	await page.getByRole('button', { name: 'Create in draft' }).click();
	await expect(page).toHaveURL(/\/config\/groups\/group=[0-9a-f-]+\/general$/);
	const groupUrl = page.url();
	await addListOption(page, 'domain-name-servers', ['192.168.30.53']);
	await addDuration(page, 'default-lease-time', '2', 'hours');
	await expect(page.getByText('7200').first()).toBeVisible();
	await addDuration(page, 'max-lease-time', '100', 'hours');
	await expect(page.getByRole('button', { name: /^Edit statement/ })).toHaveCount(2);
	await rowsLineUp(page, 2);
	await section(page, 'Members').click();
	await expect(page.getByText('No members')).toBeVisible();

	// Class, statement, subclass
	await openTab(page, 'Classes');
	await page.getByRole('link', { name: 'New class' }).click();
	await expect(page.getByRole('heading', { name: 'New class', level: 1 })).toBeVisible();
	await page.getByLabel('Name', { exact: true }).fill('e2e-class');
	await page.getByRole('button', { name: 'Create in draft' }).click();
	await expect(page).toHaveURL(/\/config\/classes\/class=[0-9a-f-]+\/general$/);
	const classUrl = page.url();
	await section(page, 'Statements').click();
	await page.getByRole('button', { name: '+ statement' }).click();
	await page.getByRole('button', { name: 'as text' }).click();
	await page.getByLabel('New statement', { exact: true }).fill('match if substring (option vendor-class-identifier, 0, 4) = "MSFT"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText('MSFT').first()).toBeVisible();
	await section(page, 'Subclasses').click();
	await page.getByRole('link', { name: 'New subclass' }).click();
	await expect(page.getByRole('heading', { name: 'New subclass', level: 1 })).toBeVisible();
	await page.getByLabel('Data', { exact: true }).fill('"abc"');
	await page.getByRole('button', { name: 'Create in draft' }).click();
	await expect(page).toHaveURL(/\/config\/subclasses\/subclass=[0-9a-f-]+\/general$/);
	await expect(page.locator('nav.crumb').getByRole('link', { name: 'e2e-class' })).toBeVisible();

	// Failover peer: a lone peer is refused (S-peer-unused), so queue it only.
	await openTab(page, 'Failover peers');
	await page.getByRole('link', { name: 'New failover peer' }).click();
	await expect(page.getByRole('heading', { name: 'New failover peer', level: 1 })).toBeVisible();
	await page.getByLabel('Name', { exact: true }).fill('e2e-peer');
	const rows = ['primary', 'address 192.168.30.10', 'port 647', 'peer address 192.168.30.11', 'peer port 647', 'max-response-delay 60', 'max-unacked-updates 10', 'mclt 3600', 'split 128', 'load balance max seconds 3'];
	for (let i = 0; i < rows.length; i++) {
		await page.getByRole('button', { name: 'Add statement' }).click();
		await page.getByLabel(`Statement ${i + 1}`, { exact: true }).fill(rows[i]);
	}
	await page.getByRole('button', { name: 'Add to batch' }).click();
	await expect(page).toHaveURL(/\/config\/failover-peers\/failover-peer=[0-9a-f-]+\/general$/);
	await page.goto('/operations/batch');
	await expect(page.getByText('/v1/failover-peers').first()).toBeVisible();
	await page.getByRole('button', { name: 'Clear' }).click();
	await page.getByRole('button', { name: 'Clear batch' }).click();
	await expect(page.getByText('0 steps')).toBeVisible();

	// Draft diff
	await page.goto('/operations/draft/diff');
	const diff = page.locator('main');
	await expect(diff).toContainText('group e2e-group');
	await expect(diff).toContainText('option domain-name-servers 192.168.30.53');
	await expect(diff).toContainText('default-lease-time 7200');
	await expect(diff).toContainText('class "e2e-class"');
	await expect(diff).toContainText('subclass "e2e-class" "abc"');

	// Tabs by URL
	for (const [url, tab] of [[groupUrl.replace(/general$/, 'history'), 'History'], [classUrl.replace(/general$/, 'other'), 'Other']]) {
		await page.goto(url);
		await expect(section(page, tab)).toHaveAttribute('aria-current', 'page');
	}

	// Old URLs
	for (const p of ['keys', 'option-defs', 'zones']) {
		await page.goto('/' + p);
		await expect(page).toHaveURL(new RegExp(`/config/${p}$`));
	}
	expect(csp).toEqual([]);
});
