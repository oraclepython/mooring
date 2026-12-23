import { redirect } from '@sveltejs/kit';
import { globalHref } from '../../lib/globaltabs';

// The Global page moved (leg 17b); an old link keeps its whole query.
export function load({ url }: { url: URL }) {
	redirect(307, globalHref(undefined, url.search));
}
