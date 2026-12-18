import { test, expect, request as pwRequest, type Page } from '@playwright/test';
import { token, loginClean, handEditReplace, restoreLive, addToBatch, openTab } from './helpers';

const skip = token === '' || process.env.MOORING_E2E_PROFILE !== 'ns10';
const REASON = 'needs MOORING_E2E_TOKEN and a stack started with MOORING_PROFILE=ns10 (MOORING_E2E_PROFILE=ns10)';

const auth = () => ({ Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' });
const api = (path: string) => new URL(path, process.env.MOORING_E2E_URL).toString();

// The stack serves a self-signed certificate: use a Playwright request context, not Node's fetch.
const ctx = () => pwRequest.newContext({ ignoreHTTPSErrors: true, extraHTTPHeaders: auth() });

async function discardDraft() {
	if (skip) return;
	const c = await ctx();
	const tag = (await c.head(api('/api/v1/draft'))).headers()['etag'];
	if (tag) await c.delete(api('/api/v1/draft'), { headers: { 'If-Match': tag } });
	await c.dispose();
}

test.afterEach(async () => {
	await restoreLive();
	await discardDraft();
});

async function openSubnet(page: Page) {
	await openTab(page, 'Subnets');
	await page.locator('a[href^="/network/subnets/"]').filter({ hasText: '192.168.40.0/24' }).first().click();
	// The ranges panel is on the subnet's Address map tab.
	await page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: /^Address map/ }).click();
	await expect(page.getByRole('heading', { name: /Ranges — 192\.168\.40\.0\/24/ })).toBeVisible();
	// The rows load after the heading shows; wait for them before typing.
	await expect(page.getByLabel('Static low', { exact: true })).toHaveValue('192.168.40.2');
}

async function testBatch(page: Page) {
	await openTab(page, 'Batch');
	await expect(page).toHaveURL(/\/batch/);
	await page.getByRole('button', { name: 'Test batch' }).click();
}

test('ranges panel: Stage, the C3 refusal and its way out, broadcast, an option refusal', async ({ page }) => {
	test.skip(skip, REASON);
	await loginClean(page);
	await openSubnet(page);

	// 1. The panel shows the ns10 ranges.
	const val = (name: string) => page.getByLabel(name, { exact: true });
	await expect(val('Static low')).toHaveValue('192.168.40.2');
	await expect(val('Static high')).toHaveValue('192.168.40.19');
	await expect(val('Reservation low')).toHaveValue('192.168.40.20');
	await expect(val('Reservation high')).toHaveValue('192.168.40.150');
	await expect(page.getByLabel(/^Pool .* · range #0 low$/)).toHaveValue('192.168.40.151');
	await expect(page.getByLabel(/^Pool .* · range #0 high$/)).toHaveValue('192.168.40.253');
	await expect(page.getByRole('region', { name: /^Ranges/ }).getByRole('button', { name: /^Apply/ })).toHaveCount(0);

	// 2. Move the pool low to .112 and Stage.
	await page.getByLabel(/^Pool .* · range #0 low$/).fill('192.168.40.112');
	await page.getByRole('button', { name: /^Stage Pool / }).click();
	await expect(page.getByText('staged · step 1')).toBeVisible();

	// 3. The batch test refuses it (ns10-C3).
	await testBatch(page);
	await expect(page.getByText(/ns10-C3/).first()).toBeVisible();

	// 4. Shrink the reservation and Stage.
	await openSubnet(page);
	await val('Reservation high').fill('192.168.40.111');
	await page.getByRole('button', { name: 'Stage Reservation' }).click();
	await expect(page.getByRole('row', { name: /^Reservation/ }).getByText('staged · step 2')).toBeVisible();

	// 5. The batch test passes now.
	await testBatch(page);
	await expect(page.getByText('dhcpd -t passed')).toBeVisible();
	await expect(page.getByText(/ns10-C3/)).toHaveCount(0);

	// 6. A pool high at the broadcast address is refused at Stage.
	await openSubnet(page);
	await page.getByLabel(/^Pool .* · range #0 high$/).fill('192.168.40.255');
	await page.getByRole('button', { name: /^Stage Pool / }).click();
	await expect(page.getByText("192.168.40.255 is the subnet's broadcast address")).toBeVisible();
	await expect(page.getByRole('navigation', { name: 'Areas' }).getByRole('link', { name: /^Operations/ })).toContainText('2');

	// 7. An Add to batch refusal elsewhere on the page: an option value the backend refuses (a semicolon).
	await page.reload();
	const batchSize = () =>
		page.evaluate(() => {
			try {
				return (JSON.parse(localStorage.getItem('mooring-batch-v2') ?? '[]') as unknown[]).length;
			} catch {
				return 0;
			}
		});
	const stepsBefore = await batchSize();
	// The options editor is on the subnet's Options tab (the reload kept the Address map tab).
	await page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: /^Options/ }).click();
	await page.getByRole('button', { name: '+ option' }).click();
	await page.getByLabel('New option name').fill('routers');
	await page.getByLabel('New option value 1', { exact: true }).fill('a;b');
	await page.getByRole('button', { name: 'Add to batch' }).last().click();
	await expect(page.getByRole('alert').filter({ hasText: 'statement must not contain ";", braces, a newline or a comment' }).first()).toBeVisible();
	expect(await batchSize()).toBe(stepsBefore);

	// 8. Leave the queue empty for the specs that share this stack.
	await openTab(page, 'Batch');
	await page.getByRole('button', { name: 'Clear', exact: true }).click();
	await page.getByRole('button', { name: 'Clear batch' }).click();
});

test('draft overlap: the band names the hand edit and links to the draft', async ({ page }) => {
	test.skip(skip, REASON);
	await loginClean(page);
	const c = await ctx();
	const subs = await (await c.get(api('/api/v1/subnets'))).json();
	const sub = subs.subnets.find((s: { network: string }) => s.network === '192.168.30.0/24');
	const pl = await (await c.get(api(`/api/v1/pools?subnet=${sub.id}`))).json();
	const id = pl.pools[0].id;
	const tag = (await c.head(api('/api/v1/draft'))).headers()['etag'];
	const res = await c.post(api('/api/v1/draft/batch'), {
		headers: { 'If-Match': tag },
		data: { operations: [{ method: 'PATCH', path: `/v1/pools/${id}`, body: { ranges: [{ low: '192.168.30.160', high: '192.168.30.253' }] } }] }
	});
	expect(res.status()).toBe(200);
	await c.dispose();
	await handEditReplace('range 192.168.30.151 192.168.30.253;', 'range 192.168.30.170 192.168.30.253;');
	await expect(page.getByText(/Your draft overlaps this hand edit:/)).toBeVisible({ timeout: 10_000 });
	await expect(page.getByRole('link', { name: 'Draft', exact: true })).toBeVisible();
});
