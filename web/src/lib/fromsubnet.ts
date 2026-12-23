import { idPath } from './api/paths';

const subnetIdRe = /^subnet=[0-9a-f-]+$/;

/** subnetParam is the subnet id in the query parameter `name`, or null when it is missing or malformed. */
export function subnetParam(url: { searchParams: { get(name: string): string | null } }, name: string): string | null {
	const v = url.searchParams.get(name);
	return v && subnetIdRe.test(v) ? v : null;
}

/** fromQuery is the query string that tells a reservation page which subnet the user started from ('' when none). */
export const fromQuery = (subnet: string | null): string => (subnet ? `?from=${idPath(subnet)}` : '');

/** reservationsHref is the reservations list the user started from: the subnet's own, or the overall one. */
export const reservationsHref = (subnet: string | null): string => (subnet ? `/network/subnets/${idPath(subnet)}/reservations` : '/network/reservations');
