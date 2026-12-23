import { redirect } from '@sveltejs/kit';
import { globalHref } from '../../../lib/globaltabs';

// The DHCP server settings moved to DHCP config (#187).
export function load({ url }: { url: URL }) {
	redirect(307, globalHref(undefined, url.search));
}
