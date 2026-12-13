import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../lib/testing-page.svelte'));
import Keys from './keys/+page.svelte';
import Zones from './zones/+page.svelte';
import Defs from './option-defs/+page.svelte';
import Spaces from './option-spaces/+page.svelte';

const U = '01a2421f-1f6d-7173-ac8f-e711a9bf8350';
afterEach(() => vi.unstubAllGlobals());
function serve(path: string, body: unknown) {
	const seen: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === path) {
			seen.push(u.search);
			return Response.json(body);
		}
		return new Response(null, { status: 500 });
	});
	return seen;
}
const pg = { total: 1, offset: 0, limit: 50 };

it('keys: rows link by id, no secret shown', async () => {
	const seen = serve('/v1/keys', { keys: [{ id: `key=${U}`, name: 'ddns-key', algorithm: 'hmac-sha256', secret: '[REDACTED]' }], page: pg });
	render(Keys);
	expect(await screen.findByText('ddns-key')).toBeVisible();
	expect(document.querySelector(`a[href="/config/keys/key=${U}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New key' })).toHaveAttribute('href', '/config/keys/new');
	expect(screen.getByText('hmac-sha256')).toBeVisible();
	expect(document.body.innerHTML).not.toContain('REDACTED');
	expect(seen[0]).toContain('limit=');
});

it('zones: rows link by id', async () => {
	serve('/v1/zones', { zones: [{ id: `zone=${U}`, name: 'example.test.', primary: ['192.0.2.53'], secondary: [] }], page: pg });
	render(Zones);
	expect(await screen.findByText('example.test.')).toBeVisible();
	expect(document.querySelector(`a[href="/config/zones/zone=${U}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New zone' })).toHaveAttribute('href', '/config/zones/new');
});

it('option definitions: key, code and format, link to the spaces', async () => {
	serve('/v1/option-definitions', { option_definitions: [{ id: `option-def=${U}`, key: 'site.vendor', space: 'site', name: 'vendor', code: 12, format: 'text' }], page: pg });
	render(Defs);
	expect(await screen.findByText('site.vendor')).toBeVisible();
	expect(screen.getByText('12')).toBeVisible();
	expect(screen.getByText('text')).toBeVisible();
	expect(document.querySelector(`a[href="/config/option-defs/option-def=${U}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New option definition' })).toHaveAttribute('href', '/config/option-defs/new');
	expect(screen.getByRole('link', { name: 'Option spaces' })).toHaveAttribute('href', '/config/option-spaces');
});

it('option spaces: widths and hash size, link back to the definitions', async () => {
	serve('/v1/option-spaces', { option_spaces: [{ id: `option-space=${U}`, name: 'site', code_width: 1, length_width: 2, hash_size: 17 }], page: pg });
	render(Spaces);
	expect(await screen.findByText('site')).toBeVisible();
	expect(screen.getByText('17')).toBeVisible();
	expect(document.querySelector(`a[href="/config/option-spaces/option-space=${U}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New option space' })).toHaveAttribute('href', '/config/option-spaces/new');
	expect(screen.getByRole('link', { name: 'Option definitions' })).toHaveAttribute('href', '/config/option-defs');
});
