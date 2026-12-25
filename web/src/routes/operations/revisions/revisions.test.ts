import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './+page.svelte';
import { fmtTime } from '../../../lib/time';

const rev = { id: 'abcdef123456789', cause: 'deploy', summary: 'added host x', created_at: '2026-12-10T10:00:00Z' };

beforeEach(() => {
	pg.url = new URL('http://x/operations/revisions');
	vi.mocked(goto).mockClear();
});

/** stub answers GET /v1/revisions and returns the query strings asked. */
function stub(total = 1) {
	const asked: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		asked.push(new URL(req.url).search);
		return Response.json({ revisions: [rev], page: { total } });
	});
	return asked;
}

it('lists revisions: short id, cause, summary, time', async () => {
	stub();
	render(Page);
	expect(await screen.findByText('abcdef12')).toBeInTheDocument();
	expect(screen.getByText('deploy')).toBeInTheDocument();
	expect(screen.getByText('added host x')).toBeInTheDocument();
	expect(screen.getByText(fmtTime(rev.created_at, null))).toBeInTheDocument();
	expect(screen.getByRole('textbox', { name: 'Id, cause or summary' })).toBeInTheDocument();
});

it('asks for the first page of 25 and pages', async () => {
	const asked = stub(60);
	render(Page);
	await screen.findByText('abcdef12');
	expect(asked).toEqual(['?limit=25&offset=0']);
	expect(screen.getByText('1–25 of 60')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(goto).toHaveBeenCalledWith('/operations/revisions?offset=25', { reset: false });
});
