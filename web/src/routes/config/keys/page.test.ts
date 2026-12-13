import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './[id]/[tab]/+page.svelte';
import New from './new/+page.svelte';

const K = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
const key = { id: K, name: 'ddns-key', algorithm: 'hmac-sha256', secret: '[REDACTED]', parent: 'global', comments: [] };
let patches: { url: string; body: any }[] = [];
beforeEach(() => {
	patches = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'PATCH') {
			patches.push({ url: path, body: await req.json() });
			return Response.json({ ...key, algorithm: 'hmac-sha512', effects: [], warnings: [] }, { headers: { ETag: '"d2"' } });
		}
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/keys/${K}`) return Response.json(key);
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	pg.params = { id: K, tab };
	pg.url = new URL(`http://x/config/keys/${K}/${tab}`);
};

it('General shows the key, never its secret', async () => {
	at('general');
	render(Page);
	expect(await screen.findByRole('heading', { name: 'ddns-key' })).toBeVisible();
	const secret = (await screen.findByLabelText('Secret')) as HTMLInputElement;
	expect(secret.value).toBe('');
	expect(document.body.innerHTML).not.toContain('REDACTED');
	expect(screen.getByRole('link', { name: 'History' })).toBeVisible();
});

it('an algorithm change is one PATCH without a secret, and the form starts again empty', async () => {
	at('general');
	render(Page);
	await fireEvent.change(await screen.findByLabelText('Algorithm'), { target: { value: 'hmac-sha512' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	await vi.waitFor(() => expect(patches.length).toBe(1));
	expect(patches[0]).toEqual({ url: `/v1/keys/${K}`, body: { algorithm: 'hmac-sha512' } });
	expect(((await screen.findByLabelText('Secret')) as HTMLInputElement).value).toBe('');
});

it('the new page has a crumb back to the list', async () => {
	pg.params = {};
	pg.url = new URL('http://x/config/keys/new');
	render(New);
	expect(await screen.findByRole('heading', { name: 'New key' })).toBeVisible();
	expect(screen.getByRole('link', { name: 'Keys' })).toHaveAttribute('href', '/config/keys');
});
