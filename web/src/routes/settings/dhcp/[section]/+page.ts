import { redirect } from '@sveltejs/kit';
import { globalHref } from '../../../../lib/globaltabs';

// The DHCP server settings moved to DHCP config (#187).
export function load({ params, url }: { params: { section: string }; url: URL }) {
	redirect(307, globalHref(params.section, url.search));
}
