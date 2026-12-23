import { redirect } from '@sveltejs/kit';
import { globalHref } from '../../../lib/globaltabs';

export function load({ url }: { url: URL }) {
	redirect(307, globalHref(undefined, url.search));
}
