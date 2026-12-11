import { render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
const state = vi.hoisted(() => ({ page: { url: new URL('http://x/deployments-x') } }));
vi.mock('$app/state', () => state);
import Sidebar from './Sidebar.svelte';

it('active matches the path or its children, not a longer sibling name', () => {
	state.page.url = new URL('http://x/deployments-x');
	const r = render(Sidebar);
	expect(screen.getByRole('link', { name: 'Deployments' })).not.toHaveClass('active');
	r.unmount();
	state.page.url = new URL('http://x/deployments/d1');
	render(Sidebar);
	expect(screen.getByRole('link', { name: 'Deployments' })).toHaveClass('active');
});

it('Batch shows the queue length', async () => {
	const { clear, queue } = await import('../stores/batch');
	clear();
	queue({ method: 'DELETE', path: '/v1/x' });
	render(Sidebar);
	expect(screen.getByRole('link', { name: 'Batch (1)' })).toBeInTheDocument();
	clear();
});

it('Events follows Drift', () => {
	render(Sidebar);
	const links = screen.getAllByRole('link').map((a) => a.textContent);
	expect(links.indexOf('Events')).toBe(links.indexOf('Drift') + 1);
	expect(screen.getByRole('link', { name: 'Events' })).toHaveAttribute('href', '/events');
});

it('History follows Events', () => {
	render(Sidebar);
	const links = screen.getAllByRole('link').map((a) => a.textContent);
	expect(links.indexOf('History')).toBe(links.indexOf('Events') + 1);
	expect(screen.getByRole('link', { name: 'History' })).toHaveAttribute('href', '/history');
});

it('DNS follows History', () => {
	render(Sidebar);
	const links = screen.getAllByRole('link').map((a) => a.textContent);
	expect(links.indexOf('DNS')).toBe(links.indexOf('History') + 1);
	expect(screen.getByRole('link', { name: 'DNS' })).toHaveAttribute('href', '/dns');
});

it('Lifecycle follows DNS', () => {
	render(Sidebar);
	const links = screen.getAllByRole('link').map((a) => a.textContent);
	expect(links.indexOf('Lifecycle')).toBe(links.indexOf('DNS') + 1);
	expect(screen.getByRole('link', { name: 'Lifecycle' })).toHaveAttribute('href', '/lifecycle');
});
