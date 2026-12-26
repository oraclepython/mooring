import { readFileSync, renameSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, type Page } from '@playwright/test';

export const token = process.env.MOORING_E2E_TOKEN ?? '';

// Restarting dhcpd on the host's Docker bridge makes Chromium abort in-flight
// requests with net::ERR_NETWORK_CHANGED. Send the deploy POST from Node
// (same request, same cookies and headers) so the browser stack is not involved.
export async function routeDeploy(page: Page) {
	await page.route('**/v1/deployments', async (route) => {
		if (route.request().method() !== 'POST') return route.continue();
		await route.fulfill({ response: await route.fetch({ timeout: 0 }) });
	});
}

// No CSP violation may reach the console.
export function watchCsp(page: Page): string[] {
	const csp: string[] = [];
	page.on('console', (m) => {
		const t = m.text();
		if (t.includes('Content Security Policy')) csp.push(t.slice(0, 200));
	});
	return csp;
}

// Log in and leave with an empty draft (specs share one stack and one draft).
export async function loginClean(page: Page) {
	await page.goto('/');
	await expect(page).toHaveURL(/\/login/);
	await page.getByLabel('API token').fill(token);
	// The draft bar says "No changes" until GET /v1/draft has answered; wait for it.
	const draftAnswer = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/draft' && r.request().method() === 'GET');
	await page.getByRole('button', { name: 'Log in' }).click();
	await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
	await draftAnswer;
	await page.waitForTimeout(300);
	if (!(await page.getByText('No changes').first().isVisible())) {
		await page.getByRole('button', { name: 'Diff' }).click();
		await expect(page).toHaveURL(/\/draft\/diff/);
		await page.getByRole('button', { name: 'Discard' }).click();
		await page.getByRole('button', { name: 'Confirm' }).click();
		await expect(page.getByText('No changes').first()).toBeVisible();
		await page.goto('/');
	}
}

const liveFile = () => {
	const dir = process.env.MOORING_E2E_CONFIG_DIR;
	if (!dir) throw new Error('MOORING_E2E_CONFIG_DIR not set');
	return join(dir, 'dhcpd.conf');
};

/** readLive is the live dhcpd.conf of the e2e stack. */
export const readLive = () => readFileSync(liveFile(), 'utf8');

let original: string | null = null;

function renameOver(content: string): void {
	const live = liveFile();
	const tmp = live + '.e2e-tmp';
	writeFileSync(tmp, content, { mode: 0o644 });
	renameSync(tmp, live);
}

// handEdit appends to the live dhcpd.conf in the e2e stack the way an operator
// editing the file by hand would (write beside it, rename over; Mooring did
// not write it). The default is a host nobody else uses. restoreLive undoes it.
export async function handEdit(
	append = '\nhost e2e-ui-hand {\n\thardware ethernet 02:00:00:00:e2:20;\n\tfixed-address 192.168.30.220;\n}\n'
): Promise<void> {
	const cur = readFileSync(liveFile(), 'utf8');
	if (original === null) original = cur;
	renameOver(cur + append);
}

// handEditReplace rewrites one piece of the live file the same way (rename-over).
export async function handEditReplace(from: string, to: string): Promise<void> {
	const cur = readFileSync(liveFile(), 'utf8');
	if (!cur.includes(from)) throw new Error('handEditReplace: text not found in the live file');
	if (original === null) original = cur;
	renameOver(cur.replace(from, to));
}

// restoreLive puts the live file back as it was before the first handEdit.
export async function restoreLive(): Promise<void> {
	if (original === null) return;
	renameOver(original);
	original = null;
}

/** addToBatch clicks Add to batch and waits until the backend's Stage check accepted the step and it is queued. */
export async function addToBatch(page: Page): Promise<void> {
	const size = () => {
		try {
			return (JSON.parse(localStorage.getItem('mooring-batch-v2') ?? '[]') as unknown[]).length;
		} catch {
			return 0;
		}
	};
	const before = await page.evaluate(size);
	await page.getByRole('button', { name: 'Add to batch' }).click();
	await page.waitForFunction((n) => {
		try {
			return (JSON.parse(localStorage.getItem('mooring-batch-v2') ?? '[]') as unknown[]).length > n;
		} catch {
			return false;
		}
	}, before);
}

const areaOf: Record<string, string> = { Subnets: 'Network', Pools: 'Network', Reservations: 'Network', Leases: 'Network', Draft: 'Operations', Batch: 'Operations', Deploy: 'Operations', Deployments: 'Operations', Revisions: 'Operations', Drift: 'Operations', Activity: 'Operations', Groups: 'DHCP config', Classes: 'DHCP config', 'Failover peers': 'DHCP config', Keys: 'DHCP config', Zones: 'DHCP config', 'Global settings': 'DHCP config' };

/** openTab opens a tab by clicking it (client-side navigation, as a user would); when its tab row is not showing, the area bar goes first. */
export async function openTab(page: Page, label: string): Promise<void> {
	const tab = page.getByRole('navigation', { name: 'Tabs' }).getByRole('link', { name: label, exact: true });
	if (!(await tab.isVisible())) await page.getByRole('navigation', { name: 'Areas' }).getByRole('link', { name: areaOf[label] }).click();
	await tab.click();
	await expect(page.getByRole('heading', { level: 1 }).first()).toBeVisible();
}

export const section = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: new RegExp('^' + name) });

export async function addListOption(page: Page, name: string, items: string[]) {
	await section(page, 'Options').click();
	await page.getByRole('button', { name: '+ option' }).click();
	await page.getByLabel('New option name').fill(name);
	for (let i = 0; i < items.length; i++) {
		if (i > 0) await page.getByRole('button', { name: 'Add item to New option value' }).click();
		await page.getByLabel(`New option value ${i + 1}`, { exact: true }).fill(items[i]);
	}
	await page.getByRole('button', { name: 'Apply to draft' }).click();
	await expect(page.getByText(items.join(', ')).first()).toBeVisible();
}

export async function addDuration(page: Page, name: string, n: string, unit: string) {
	await section(page, 'Statements').click();
	await page.getByRole('button', { name: '+ statement' }).click();
	await page.getByLabel('New statement parameter').fill(name);
	await page.getByLabel('New statement value', { exact: true }).fill(n);
	await page.getByLabel('New statement value unit').selectOption(unit);
	await page.getByRole('button', { name: 'Apply to draft' }).click();
}


// The buttons of a list stand in columns: each kind has one left edge over all rows, and one height and top within a row.
export async function rowsLineUp(page: Page, rows: number) {
	const runs = page.locator('main .rowactions:visible').filter({ has: page.getByRole('button', { name: /^Edit/ }) });
	await expect(runs).toHaveCount(rows);
	const boxes = await runs.evaluateAll((els) =>
		els.map((el) => [...el.querySelectorAll('button')].slice(-3).map((b) => ({ x: Math.round(b.getBoundingClientRect().x), top: Math.round(b.getBoundingClientRect().top), h: Math.round(b.getBoundingClientRect().height) })))
	);
	for (const row of boxes) {
		expect(row.map((b) => b.x)).toEqual(boxes[0].map((b) => b.x));
		expect(new Set(row.map((b) => `${b.top}/${b.h}`)).size).toBe(1);
	}
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
}
