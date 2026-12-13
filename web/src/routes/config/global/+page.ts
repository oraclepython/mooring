import { redirect } from '@sveltejs/kit';

// The Global page is tabbed (leg 17b); it opens on Options.
export function load({ url }: { url: URL }) {
	redirect(307, '/config/global/options' + url.search);
}
