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

// No CSP violation may reach the console. SvelteKit's own route announcer
// carries an inline style (hash S8qMpv...) that cannot be avoided; it is
// hidden by theme.css instead, so that one message is tolerated.
export function watchCsp(page: Page): string[] {
	const csp: string[] = [];
	page.on('console', (m) => {
		const t = m.text();
		if (t.includes('Content Security Policy') && !t.includes('sha256-S8qMpvo')) csp.push(t.slice(0, 200));
	});
	return csp;
}

// Log in and leave with an empty draft (specs share one stack and one draft).
export async function loginClean(page: Page) {
	await page.goto('/');
	await expect(page).toHaveURL(/\/login/);
	await page.getByLabel('API token').fill(token);
	// The draft bar says "No changes" until GET /v1/draft has answered; wait for it.
	const draftAnswer = page.waitForResponse((r) => new URL(r.url()).pathname === '/v1/draft' && r.request().method() === 'GET');
	await page.getByRole('button', { name: 'Log in' }).click();
	await expect(page).toHaveURL(/\/global/);
	await draftAnswer;
	await page.waitForTimeout(300);
	if (!(await page.getByText('No changes').isVisible())) {
		await page.getByRole('button', { name: 'Diff' }).click();
		await expect(page).toHaveURL(/\/draft\/diff/);
		await page.getByRole('button', { name: 'Discard' }).click();
		await page.getByRole('button', { name: 'Confirm' }).click();
		await expect(page.getByText('No changes')).toBeVisible();
		await page.getByRole('link', { name: 'Global' }).click();
	}
}

// handEdit appends a harmless comment to the live dhcpd.conf in the e2e stack,
// the way an operator editing the file by hand would (Mooring did not write it).
export async function handEdit(): Promise<void> {
	// TODO(task 9): implement against the e2e stack hook that edits the live dhcpd.conf.
	throw new Error('handEdit is not implemented yet (task 9)');
}
