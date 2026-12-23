import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { page as pg } from '../testing-page.svelte';
import SubnetReservations from './SubnetReservations.svelte';

afterEach(() => vi.unstubAllGlobals());

it('a failed reservations read says so and does not claim to be empty', async () => {
	vi.stubGlobal('fetch', async () => {
		throw new TypeError('down');
	});
	pg.url = new URL('http://x/network/subnets/s/reservations');
	render(SubnetReservations, { subnetId: 'subnet=1' });
	expect(await screen.findByText(/No answer from the API/)).toBeVisible();
	expect(screen.getByText('Could not be read.')).toBeVisible();
	expect(screen.queryByText('No reservations in this subnet.')).toBeNull();
});

it('a reservation is opened with the subnet it was opened from', async () => {
	const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8001';
	const H = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
	vi.stubGlobal('fetch', async () => Response.json({ reservations: [{ id: H, name: 'nas-01' }], page: { total: 1, offset: 0, limit: 25 } }));
	pg.url = new URL(`http://x/network/subnets/${SN}/reservations`);
	render(SubnetReservations, { subnetId: SN });
	expect(await screen.findByRole('link', { name: 'nas-01' })).toHaveAttribute('href', `/network/reservations/${H}/general?from=${SN}`);
});
