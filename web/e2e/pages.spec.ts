import { test, expect, request as pwRequest, type Page } from '@playwright/test';
import { loginClean, openTab, token } from './helpers';

const api = (path: string) => new URL(path, process.env.MOORING_E2E_URL).toString();
// The stack serves a self-signed certificate: use a Playwright request context, not Node's fetch.
const ctx = () => pwRequest.newContext({ ignoreHTTPSErrors: true, extraHTTPHeaders: { Authorization: `Bearer ${token}` } });

/** Twelve draft writes: twelve comments in the draft, and more than 10 revisions. */
async function seedComments() {
	const c = await ctx();
	for (let i = 1; i <= 12; i++) {
		const tag = (await c.head(api('/api/v1/draft'))).headers()['etag'];
		const res = await c.post(api('/api/v1/comments'), { headers: { 'If-Match': tag }, data: { anchor: 'global', position: 'before', text: `# e2e page ${String(i).padStart(2, '0')}` } });
		expect(res.ok(), `comment ${i}: ${res.status()}`).toBe(true);
	}
	await c.dispose();
}

test.afterEach(async () => {
	if (token === '') return;
	const c = await ctx();
	const tag = (await c.head(api('/api/v1/draft'))).headers()['etag'];
	if (tag) await c.delete(api('/api/v1/draft'), { headers: { 'If-Match': tag } });
	await c.dispose();
});

const noSideways = async (page: Page) => expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);

test('a long list is paged in the address: reload keeps the page, Back returns, a filter starts at page 1', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await loginClean(page);
	await seedComments();
	await openTab(page, 'Revisions');
	const rows = page.locator('main tbody tr');
	await page.getByLabel('Per page').selectOption('10');
	await expect(page).toHaveURL(/\/revisions\?limit=10$/);
	await expect(rows).toHaveCount(10);
	await expect(page.getByText(/^1–10 of \d+$/)).toBeVisible();
	const cause = (await rows.first().locator('td').nth(1).innerText()).trim();
	await page.getByRole('button', { name: 'Next', exact: true }).click();
	await expect(page).toHaveURL(/offset=10&limit=10/);
	await expect(page.getByText(/^11–\d+ of \d+$/)).toBeVisible();
	await noSideways(page);

	await page.reload();
	await expect(page.getByText(/^11–\d+ of \d+$/)).toBeVisible();
	await page.goBack();
	await expect(page).toHaveURL(/\/revisions\?limit=10$/);
	await expect(page.getByText(/^1–10 of \d+$/)).toBeVisible();
	await page.goForward();
	await expect(page.getByText(/^11–\d+ of \d+$/)).toBeVisible();

	const search = page.getByLabel('Id, cause or summary');
	await search.fill(cause);
	await page.getByRole('button', { name: 'Apply', exact: true }).click();
	await expect(page).toHaveURL(/\?q=[^&]+&limit=10$/); // no offset: page 1
	await expect(page.getByText(/^1–10 of \d+$/)).toBeVisible();

	// Apply with nothing changed reads the list again; the address stays and gets no second
	// history entry (the Back below would then stay on page 1).
	const address = page.url();
	const reread = page.waitForRequest((r) => new URL(r.url()).pathname === '/api/v1/revisions', { timeout: 10_000 });
	await page.getByRole('button', { name: 'Apply', exact: true }).click();
	await reread;
	expect(page.url()).toBe(address);

	// Back restores the page and the filter input.
	await page.goBack();
	await expect(page.getByText(/^11–\d+ of \d+$/)).toBeVisible();
	await expect(search).toHaveValue('');
});

test('the comments filter keeps the focus and the letters while the address changes, and starts at page 1', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await loginClean(page);
	await seedComments();
	await page.goto('/config/comments?limit=10');
	const rows = page.locator('main tbody tr');
	await expect(rows).toHaveCount(10);
	await page.getByRole('button', { name: 'Next', exact: true }).click();
	await expect(page).toHaveURL(/offset=10/);
	await expect(page.getByText(/^11–\d+ of \d+$/)).toBeVisible();

	const filter = page.getByLabel('Filter', { exact: true });
	await filter.pressSequentially('e2e ');
	await expect(page).toHaveURL(/\?q=e2e&limit=10$/); // applied while typing goes on; page 1
	await expect(filter).toBeFocused();
	await expect(filter).toHaveValue('e2e ');
	// slower than the debounce: the address changes between the letters
	await filter.pressSequentially('page 1', { delay: 400 });
	await expect(page).toHaveURL(/\?q=e2e\+page\+1&limit=10$/);
	await expect(filter).toBeFocused();
	await expect(filter).toHaveValue('e2e page 1');
	await expect(rows).toHaveCount(3); // 10, 11, 12: the API searched all comments

	await page.reload();
	await expect(filter).toHaveValue('e2e page 1');
	await expect(rows).toHaveCount(3);
});

test('every long list with a menu entry has pages', async ({ page }) => {
	test.skip(token === '', 'MOORING_E2E_TOKEN not set');
	await loginClean(page);
	const lists: [string, RegExp][] = [
		['/operations/revisions', /\/operations\/revisions$/],
		['/monitoring/events', /\/monitoring\/events$/],
		['/monitoring/log', /\/monitoring\/log$/],
		['/monitoring/dns', /\/monitoring\/dns$/],
		['/monitoring/lifecycle', /\/monitoring\/lifecycle$/],
		['/monitoring/history', /\/monitoring\/history$/],
		['/monitoring/notifications', /\/monitoring\/notifications$/],
		['/config/comments', /\/config\/comments$/]
	];
	for (const [href, url] of lists) {
		await test.step(href, async () => {
			// by the menu: the area, then its tab
			const tab = page.getByRole('navigation', { name: 'Tabs' }).locator(`a[href="${href}"]`);
			if (!(await tab.isVisible())) {
				const area = href.startsWith('/monitoring') ? 'Monitoring' : href.startsWith('/config') ? 'DHCP config' : 'Operations';
				await page.getByRole('navigation', { name: 'Areas' }).getByRole('link', { name: area }).click();
			}
			await tab.click();
			await expect(page).toHaveURL(url);
			await expect(page.getByLabel('Per page')).toBeVisible();
			await expect(page.getByText(/^\d+–\d+ of \d+$/)).toBeVisible();
			await expect(page.getByRole('button', { name: /^(Load more|Older|Newest)$/ })).toHaveCount(0);
			await noSideways(page);
		});
	}
});
