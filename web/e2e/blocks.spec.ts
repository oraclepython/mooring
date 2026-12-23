import { test, expect, type Page } from '@playwright/test';
import { token, watchCsp, loginClean, addToBatch, openTab, section } from './helpers';

const card = (page: Page) => page.locator('section.block').first();

async function globalBlocks(page: Page) {
	await openTab(page, 'Global settings');
	await expect(page.getByRole('heading', { name: 'Global settings', level: 1 })).toBeVisible();
	await section(page, 'Blocks').click();
	await expect(page.getByRole('button', { name: '+ block' })).toBeVisible();
}

test('blocks: create, edit, nest, refuse, batch and delete', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	test.setTimeout(180_000);
	const csp = watchCsp(page);
	await loginClean(page);

	// A new if with an else.
	await globalBlocks(page);
	await page.getByRole('button', { name: '+ block' }).click();
	await page.getByLabel('Condition').fill('exists agent.circuit-id');
	await page.getByLabel('Body line 1', { exact: true }).fill('set e2e-circuit = "x"');
	await page.getByRole('button', { name: '+ else' }).click();
	await page.getByLabel('else line 1', { exact: true }).fill('set e2e-circuit = "none"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(card(page)).toContainText('exists agent.circuit-id');
	await expect(card(page)).toContainText('set e2e-circuit = "x"');
	await expect(card(page)).toContainText('set e2e-circuit = "none"');

	// An elsif, then a block inside the else.
	await page.getByRole('button', { name: 'Edit if block exists agent.circuit-id' }).click();
	await page.getByRole('button', { name: '+ elsif' }).click();
	await page.getByLabel('elsif 1 condition').fill('exists agent.remote-id');
	await page.getByLabel('elsif 1 line 1', { exact: true }).fill('set e2e-circuit = "remote"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(card(page)).toContainText('exists agent.remote-id');
	await page.getByRole('button', { name: 'Add a block inside if block exists agent.circuit-id' }).click();
	await page.getByLabel('Branch').selectOption('else');
	await page.getByLabel('Condition').fill('known');
	await page.getByLabel('Body line 1', { exact: true }).fill('set e2e-nested = "one"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(card(page)).toContainText('set e2e-nested = "one"');

	// The nested block's new text shows without a reload.
	await page.getByRole('button', { name: 'Edit if block known' }).click();
	await page.getByLabel('Body line 1', { exact: true }).fill('set e2e-nested = "two"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(card(page)).toContainText('set e2e-nested = "two"');

	// A wrong condition is refused at its field; what was typed stays.
	await page.getByRole('button', { name: '+ block' }).click();
	await page.getByLabel('Condition').fill('option nope.x = "a"');
	await page.getByLabel('Body line 1', { exact: true }).fill('set e2e-bad = "x"');
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.locator('.field').filter({ has: page.getByLabel('Condition') }).getByRole('alert')).toBeVisible();
	await expect(page.getByLabel('Condition')).toHaveValue('option nope.x = "a"');
	await page.getByRole('button', { name: 'Cancel' }).click();

	// A group that is only in the batch, with a block of its own.
	await openTab(page, 'Groups');
	await page.getByRole('link', { name: 'New group' }).click();
	await expect(page.getByRole('heading', { name: 'New group', level: 1 })).toBeVisible();
	await page.getByLabel('Name', { exact: true }).fill('e2e-blocks');
	await addToBatch(page);
	await expect(page.getByRole('heading', { name: 'e2e-blocks', level: 1 })).toBeVisible();
	await section(page, 'Blocks').click();
	await page.getByRole('button', { name: '+ block' }).click();
	await page.getByLabel('Block kind').selectOption('on');
	await page.getByLabel('commit', { exact: true }).check();
	await page.getByLabel('Body line 1', { exact: true }).fill('set e2e-on = "one"');
	await addToBatch(page);
	await expect(page.getByText('Added to the batch as step 2')).toBeVisible();

	await openTab(page, 'Batch');
	await page.locator('table.steps tbody tr:not(.group)').nth(1).getByRole('link', { name: 'Edit' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Editing batch step 2' })).toBeVisible();
	await page.getByLabel('Body line 1', { exact: true }).fill('set e2e-on = "two"');
	await page.getByRole('button', { name: 'Update step' }).click();
	await expect(page).toHaveURL(/\/operations\/batch/);
	await page.getByRole('button', { name: 'Test batch' }).click();
	await expect(page.getByText('dhcpd -t passed')).toBeVisible({ timeout: 60_000 });

	// Clean up.
	await page.getByRole('button', { name: 'Clear', exact: true }).click();
	await page.getByRole('button', { name: 'Clear batch' }).click();
	await expect(page.locator('table.steps tbody tr:not(.group)')).toHaveCount(0);
	await globalBlocks(page);
	await page.getByRole('button', { name: 'Delete if block exists agent.circuit-id' }).click();
	await page.getByRole('button', { name: 'Delete', exact: true }).click();
	await expect(page.getByText('No blocks.')).toBeVisible();
	await openTab(page, 'Draft');
	// Created and deleted again, the blocks may leave nothing to discard.
	const discard = page.getByRole('button', { name: 'Discard' });
	await expect(discard.or(page.getByText('No changes').first()).first()).toBeVisible();
	if (await discard.isVisible()) {
		await discard.click();
		await page.getByRole('button', { name: 'Confirm' }).click();
	}
	await expect(page.getByText('No changes').first()).toBeVisible();
	expect(csp).toEqual([]);
});
