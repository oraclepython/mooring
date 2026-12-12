import { redirect } from '@sveltejs/kit';

// Zones are listed on the Keys page (17a); the Zones tab lands there.
export function load() {
	redirect(307, '/keys#zones');
}
