import { redirect } from '@sveltejs/kit';

// Moved into the Network area (leg 17b); the query stays.
export function load({ url }: { url: URL }) {
	redirect(307, '/network/subnets/new' + url.search);
}
