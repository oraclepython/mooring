import { render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import DraftBar from './DraftBar.svelte';
import { draft } from '../stores/draft';

it('shows counts and enables Deploy', () => {
	draft.set({ changes: 3, warnings: 2 });
	render(DraftBar);
	expect(screen.getByText('Draft: 3 changes · 2 warnings')).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Deploy' })).toBeEnabled();
	expect(screen.getByRole('button', { name: 'Diff' })).toBeEnabled();
});
it('no changes: Deploy and Test disabled', () => {
	draft.set({ changes: 0, warnings: 0 });
	render(DraftBar);
	expect(screen.getByText('No changes')).toBeInTheDocument();
	expect(screen.getByRole('button', { name: 'Deploy' })).toBeDisabled();
	expect(screen.getByRole('button', { name: 'Test' })).toBeDisabled();
	expect(screen.getByRole('button', { name: 'Diff' })).toBeEnabled();
});

import { dhcpdLoad, drift } from '../stores/drift';
it('drift: red band with time and Diff/Reconcile links', () => {
	draft.set({ changes: 0, warnings: 0 });
	drift.set({ id: 'a', kind: 'drift', detected_at: '2026-12-05T10:07:00Z', summary: 's' });
	render(DraftBar);
	const hhmm = new Date('2026-12-05T10:07:00Z').toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
	expect(screen.getByText(`dhcpd.conf changed on ns10 at ${hhmm}, not by Mooring`)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Diff' })).toHaveAttribute('href', '/drift');
	expect(screen.getByRole('link', { name: 'Reconcile' })).toHaveAttribute('href', '/drift');
});
it('unparseable: band with the parse error', () => {
	drift.set({ id: 'a', kind: 'unparseable', detected_at: 'x', parse_error: 'line 3: bad' });
	render(DraftBar);
	expect(screen.getByText('dhcpd.conf does not parse: line 3: bad')).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Diff' })).toBeInTheDocument();
	expect(screen.queryByRole('link', { name: 'Reconcile' })).toBeNull();
});
it('clear: no band', () => {
	drift.set({ id: 'a', kind: 'clear', detected_at: 'x' });
	render(DraftBar);
	expect(screen.queryByRole('link', { name: 'Diff' })).toBeNull();
});

it('drift with a draft overlap: the line and the Draft link', () => {
	drift.set({ id: 'a', kind: 'drift', detected_at: '2026-12-05T10:07:00Z', draft_overlap: [{ index: 2, reason: 'range 10.0.0.5-10.0.0.9 changed' }] });
	const { container } = render(DraftBar);
	const p = container.querySelector('p.overlap')!;
	expect(p.textContent).toContain('Your draft overlaps this hand edit: range 10.0.0.5-10.0.0.9 changed. Discard the draft or edit dhcpd.conf back.');
	expect(p.textContent).not.toContain('2');
	expect(screen.getByRole('link', { name: 'Draft' })).toHaveAttribute('href', '/draft/diff');
});
it('drift with an empty overlap list: no overlap line', () => {
	drift.set({ id: 'a', kind: 'drift', detected_at: 'x', draft_overlap: [] });
	const { container } = render(DraftBar);
	expect(container.querySelector('.overlap')).toBeNull();
});
it('unparseable: no overlap line', () => {
	drift.set({ id: 'a', kind: 'unparseable', detected_at: 'x', parse_error: 'e', draft_overlap: [{ index: 0, reason: 'r' }] });
	const { container } = render(DraftBar);
	expect(container.querySelector('.overlap')).toBeNull();
});

it('dhcpd stale with drift clear: band shown', () => {
	drift.set({ id: 'a', kind: 'clear', detected_at: 'x' });
	dhcpdLoad.set({ state: 'stale', started_at: '2026-12-05T09:00:00Z', file_changed_at: '2026-12-05T10:00:00Z' });
	const { container } = render(DraftBar);
	const el = container.querySelector('.driftband.dhcpd');
	expect(el?.textContent).toContain('has not been restarted');
	expect(el?.textContent).toContain(new Date('2026-12-05T10:00:00Z').toLocaleString());
});
it('dhcpd not_running: band shown', () => {
	dhcpdLoad.set({ state: 'not_running', started_at: '', file_changed_at: '' });
	const { container } = render(DraftBar);
	expect(container.querySelector('.dhcpd')?.textContent).toContain('dhcpd (isc-dhcpd) is not running.');
});
it.each(['loaded', 'unknown'])('dhcpd %s: no band', (state) => {
	dhcpdLoad.set({ state, started_at: '', file_changed_at: '' });
	const { container } = render(DraftBar);
	expect(container.querySelector('.dhcpd')).toBeNull();
});
