import { screen, waitFor } from '@testing-library/svelte';
import { expect, vi } from 'vitest';

/** checked waits until every Add to batch button has finished its backend Stage check. */
export const checked = (): Promise<void> => waitFor(() => expect(screen.queryByText('Checking…')).not.toBeInTheDocument());

/** stubCheck answers GET /v1/draft and POST /v1/draft/batch/check as an accepting backend (for tests that do not care about other calls). */
export function stubCheck(): void {
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (req.method === 'GET' && path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (req.method === 'POST' && path === '/v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		return new Response(null, { status: 500 });
	});
}
