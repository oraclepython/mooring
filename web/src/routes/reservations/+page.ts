import { redirect } from '@sveltejs/kit';

// The list moved into the Network area (leg 17a); old links keep their filters.
export function load({ url }: { url: URL }) {
	redirect(307, '/network/reservations' + url.search);
}
