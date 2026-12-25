import { fmtClock, fmtTime } from '../time';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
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

import { dhcpdLoad, drift, lastRestart, live } from '../stores/drift';
it('drift: red band with time and Diff/Reconcile links', () => {
	draft.set({ changes: 0, warnings: 0 });
	drift.set({ id: 'a', kind: 'drift', detected_at: '2026-12-05T10:07:00Z', summary: 's' });
	render(DraftBar);
	const hhmm = fmtClock('2026-12-05T10:07:00Z');
	expect(screen.getByText(`dhcpd.conf changed on ns10 at ${hhmm}, not by Mooring`)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Diff' })).toHaveAttribute('href', '/operations/drift');
	expect(screen.getByRole('link', { name: 'Reconcile' })).toHaveAttribute('href', '/operations/drift');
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
	expect(screen.getByRole('link', { name: 'Draft' })).toHaveAttribute('href', '/operations/draft/diff');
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
	expect(el?.textContent).toContain(fmtTime('2026-12-05T10:00:00Z'));
});
it('dhcpd not_running: band shown', () => {
	dhcpdLoad.set({ state: 'not_running', started_at: '', file_changed_at: '' });
	const { container } = render(DraftBar);
	expect(container.querySelector('.dhcpd')?.textContent).toContain('dhcpd (isc-dhcpd) is not running.');
});
it.each(['loaded', 'unknown'])('dhcpd %s: no band', (state) => {
	dhcpdLoad.set({ state: state as 'loaded' | 'unknown', started_at: '', file_changed_at: '', loaded_at: '' });
	const { container } = render(DraftBar);
	expect(container.querySelector('.dhcpd')).toBeNull();
});

const dh = (state: string, reason: string, open = false) => ({
	state,
	started_at: '',
	file_changed_at: '2026-12-05T10:00:00Z',
	loaded_at: '',
	gate: { open, reason, since: '' }
});
const gateBand = (c: HTMLElement) => c.querySelector('.driftband.gate');
it.each([
	['dhcpd-died', 'dhcpd died'],
	['dhcpd-config-error', 'dhcpd refused its configuration'],
	['not-running', 'dhcpd is not running'],
	['not-ready', 'dhcpd is running but has not reported ready'],
	['unknown', 'its state cannot be read']
])('gate closed (%s): band with the reason in words and the button', (reason, words) => {
	drift.set({ id: 'a', kind: 'clear', detected_at: 'x' });
	dhcpdLoad.set(dh('unknown', reason) as never);
	const { container } = render(DraftBar);
	expect(gateBand(container)?.textContent).toContain(`dhcpd is not ready: ${words}`);
	expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeInTheDocument();
});
it.each(['deploying', 'restarting', 'drift'])('gate closed (%s): no gate band', (reason) => {
	drift.set({ id: 'a', kind: 'clear', detected_at: 'x' });
	dhcpdLoad.set(dh('unknown', reason) as never);
	const { container } = render(DraftBar);
	expect(gateBand(container)).toBeNull();
	expect(screen.queryByRole('button', { name: 'Restart dhcpd' })).toBeNull();
});
it('gate closed (events-unavailable): its own band, no restart button', () => {
	drift.set({ id: 'a', kind: 'clear', detected_at: 'x' });
	dhcpdLoad.set(dh('unknown', 'events-unavailable') as never);
	const { container } = render(DraftBar);
	expect(container.querySelector('.driftband.events')?.textContent).toContain("Mooring cannot see dhcpd's events (helper events socket); the gate is closed.");
	expect(gateBand(container)).toBeNull();
	expect(screen.queryByRole('button', { name: 'Restart dhcpd' })).toBeNull();
});
it('gate open: no gate band', () => {
	dhcpdLoad.set(dh('loaded', '', true) as never);
	const { container } = render(DraftBar);
	expect(gateBand(container)).toBeNull();
});
it('stale and not_running bands carry the Restart dhcpd button', () => {
	dhcpdLoad.set(dh('stale', '', true) as never);
	const a = render(DraftBar);
	expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeInTheDocument();
	a.unmount();
	dhcpdLoad.set(dh('not_running', '', true) as never);
	render(DraftBar);
	expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeInTheDocument();
});
it('a closed gate with a stale file shows both texts and one button', () => {
	dhcpdLoad.set(dh('stale', 'dhcpd-config-error') as never);
	const { container } = render(DraftBar);
	expect(container.querySelector('.driftband.gate')?.textContent).toContain('dhcpd is not ready: dhcpd refused its configuration');
	expect(container.textContent).toContain('has not been restarted');
	expect(screen.getAllByRole('button', { name: 'Restart dhcpd' })).toHaveLength(1);
});
it('a closed gate with not_running shows both texts and one button', () => {
	dhcpdLoad.set(dh('not_running', 'not-running') as never);
	const { container } = render(DraftBar);
	expect(container.textContent).toContain('dhcpd is not ready: dhcpd is not running');
	expect(container.textContent).toContain('dhcpd (isc-dhcpd) is not running.');
	expect(screen.getAllByRole('button', { name: 'Restart dhcpd' })).toHaveLength(1);
});
it('the restart result outlives the band until dismissed', async () => {
	vi.stubGlobal('fetch', async (req: Request) => (req.method === 'POST' ? Response.json({ result: 'loaded', restarted_at: 'x' }) : Response.json({})));
	dhcpdLoad.set(dh('stale', '', true) as never);
	render(DraftBar);
	await fireEvent.click(screen.getByRole('button', { name: 'Restart dhcpd' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await screen.findByText('dhcpd restarted and loaded the config.');
	dhcpdLoad.set(dh('loaded', '', true) as never); // the band unmounts
	await waitFor(() => expect(screen.queryByRole('button', { name: 'Restart dhcpd' })).toBeNull());
	expect(screen.getByText('dhcpd restarted and loaded the config.')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
	expect(screen.queryByText('dhcpd restarted and loaded the config.')).toBeNull();
	vi.unstubAllGlobals();
	lastRestart.set(null);
});

import { dismissDdns, onDhcpEvent, resetEvents } from '../stores/events';
const failure = (n: number) => ({ seq: n, id: `f${n}`, type: 'ddns-failure', time: `2026-12-10T10:0${n}:00Z`, source: 'log' as const, ip: '10.0.0.' + n, mac: '', name: n === 5 ? 'web5' : '', line: '', detail: {}, received_at: '' });
it('ddns: a burst of 5 gives one band with the count; Dismiss clears until the next failure', async () => {
	resetEvents();
	render(DraftBar);
	expect(screen.queryByText(/DNS update failed/)).toBeNull();
	for (let i = 1; i <= 5; i++) onDhcpEvent(failure(i));
	const hhmm = fmtClock('2026-12-10T10:05:00Z');
	expect(await screen.findAllByText(`DNS update failed for web5 at ${hhmm} (5 failures)`)).toHaveLength(1);
	expect(screen.getByRole('link', { name: 'Events' })).toHaveAttribute('href', '/monitoring/events');
	await fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
	expect(screen.queryByText(/DNS update failed/)).toBeNull();
	onDhcpEvent(failure(6));
	expect(await screen.findByText(/for 10\.0\.0\.6 at .* \(1 failure\)/)).toBeInTheDocument();
	dismissDdns();
});

it('live updates: interrupted shows a status band without a button', () => {
	live.set('retrying');
	render(DraftBar);
	expect(screen.getByRole('status')).toHaveTextContent('Live updates are interrupted; reconnecting. What you see may be out of date.');
	expect(screen.queryByRole('button', { name: 'Reconnect' })).toBeNull();
	live.set('ok');
});
it('live updates: stopped shows an alert with Reconnect', () => {
	live.set('stopped');
	render(DraftBar);
	expect(screen.getByRole('alert')).toHaveTextContent('Live updates stopped; this page does not follow changes any more.');
	expect(screen.getByRole('button', { name: 'Reconnect' })).toBeEnabled();
	live.set('ok');
});

import { waiting } from '../stores/changesets';
it('nothing waits: no band', () => {
	waiting.set({ total: 0, id: '', kind: '' });
	render(DraftBar);
	expect(screen.queryByText(/your answer/)).toBeNull();
});
it.each([
	['change-set', 'A change set needs your answer'],
	['deployment', 'A deployment waits for your answer']
] as const)('one waiting %s: its own words and the link to its page', (kind, words) => {
	waiting.set({ total: 1, id: 'op-1', kind });
	render(DraftBar);
	expect(screen.getByText(words)).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Answer' })).toHaveAttribute('href', '/operations/activity/op-1');
});
it('several waiting operations: the band counts them and links to the filtered list', () => {
	waiting.set({ total: 3, id: 'op-1', kind: 'deployment' });
	render(DraftBar);
	expect(screen.getByText('3 operations wait for your answer')).toBeInTheDocument();
	expect(screen.getByRole('link', { name: 'Answer' })).toHaveAttribute('href', '/operations/activity?status=needs_attention');
	waiting.set({ total: 0, id: '', kind: '' });
});
