import { redirect } from '@sveltejs/kit';

// The page moved under /config (leg 17b2); an old link or queued form keeps its query.
export function load({ url }: { url: URL }) {
	redirect(307, '/config/option-spaces/new' + url.search);
}
