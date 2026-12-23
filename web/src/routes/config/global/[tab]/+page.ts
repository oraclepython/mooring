import { redirect } from '@sveltejs/kit';
import { globalHref } from '../../../../lib/globaltabs';

// Old and unknown tab names open the right tab; the query string stays.
export function load({ params, url }: { params: { tab: string }; url: URL }) {
	const to = globalHref(params.tab, url.search);
	if (to !== `/config/global/${params.tab}` + url.search) redirect(307, to);
}
