import { test, expect, type Page } from '@playwright/test';
import { token, loginClean, handEditReplace, restoreLive, addToBatch } from './helpers';

const skip = token === '' || process.env.MOORING_E2E_PROFILE !== 'ns10';
const REASON = 'needs MOORING_E2E_TOKEN and a stack started with MOORING_PROFILE=ns10 (MOORING_E2E_PROFILE=ns10)';

const auth = () => ({ Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' });
const api = (path: string) => new URL(path, process.env.MOORING_E2E_URL).toString();

async function discardDraft() {
	if (skip) return;
	const head = await fetch(api('/v1/draft'), { method: 'HEAD', headers: auth() });
	const tag = head.headers.get('ETag');
	if (tag) await fetch(api('/v1/draft'), { method: 'DELETE', headers: { ...auth(), 'If-Match': tag } });
}

test.afterEach(async () => {
	await restoreLive();
	await discardDraft();
});

async function openSubnet(page: Page) {
	await page.getByRole('link', { name: 'Subnets' }).first().click();
	await page.getByRole('link', { name: '192.168.40.0/24' }).click();
	await expect(page.getByRole('heading', { name: /Ranges — 192\.168\.40\.0\/24/ })).toBeVisible();
}

async function testBatch(page: Page) {
	await page.getByRole('link', { name: /^Batch/ }).click();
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
	await expect(page.getByRole('button', { name: /^Apply/ })).toHaveCount(0);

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
	await expect(page.getByText('staged · step 2')).toBeVisible();

	// 5. The batch test passes now.
	await testBatch(page);
	await expect(page.getByText('dhcpd -t passed')).toBeVisible();
	await expect(page.getByText(/ns10-C3/)).toHaveCount(0);

	// 6. A pool high at the broadcast address is refused at Stage.
	await openSubnet(page);
	await page.getByLabel(/^Pool .* · range #0 high$/).fill('192.168.40.255');
	await page.getByRole('button', { name: /^Stage Pool / }).click();
	await expect(page.getByText("192.168.40.255 is the subnet's broadcast address")).toBeVisible();
	await expect(page.getByRole('link', { name: /^Batch/ })).toContainText('2');

	// 7. An Add to batch refusal elsewhere on the page: an option with an invalid value.
	await page.getByRole('button', { name: '+ option' }).click();
	await page.getByLabel('New option name').fill('routers');
	await page.getByLabel('New option value').fill('not-an-address');
	await page.getByRole('button', { name: 'Add to batch' }).click();
	await expect(page.getByRole('alert').filter({ hasText: /routers|address/i }).first()).toBeVisible();
	await expect(page.getByRole('link', { name: /^Batch/ })).toContainText('2');

	// 8. Leave the queue empty for the specs that share this stack.
	await page.getByRole('link', { name: /^Batch/ }).click();
	await page.getByRole('button', { name: 'Clear', exact: true }).click();
	await page.getByRole('button', { name: 'Clear batch' }).click();
});

test('draft overlap: the band names the hand edit and links to the draft', async ({ page }) => {
	test.skip(skip, REASON);
	await loginClean(page);
	const pools = await (await fetch(api('/v1/subnets'), { headers: auth() })).json();
	const sub = pools.subnets.find((s: { network: string }) => s.network === '192.168.30.0/24');
	const pl = await (await fetch(api(`/v1/pools?subnet=${sub.id}`), { headers: auth() })).json();
	const id = pl.pools[0].id;
	const head = await fetch(api('/v1/draft'), { method: 'HEAD', headers: auth() });
	const res = await fetch(api('/v1/draft/batch'), {
		method: 'POST',
		headers: { ...auth(), 'If-Match': head.headers.get('ETag') ?? '' },
		body: JSON.stringify({ operations: [{ method: 'PATCH', path: `/v1/pools/${id}`, body: { ranges: [{ low: '192.168.30.160', high: '192.168.30.253' }] } }] })
	});
	expect(res.status).toBe(200);
	await handEditReplace('range 192.168.30.151 192.168.30.253;', 'range 192.168.30.170 192.168.30.253;');
	await expect(page.getByText(/Your draft overlaps this hand edit:/)).toBeVisible({ timeout: 10_000 });
	await expect(page.getByRole('link', { name: 'Draft', exact: true })).toBeVisible();
});
