import { redirect } from '@sveltejs/kit';

const TABS = ['general', 'history'];

// Any other tab name opens General; the query string stays.
export function load({ params, url }: { params: { id: string; tab: string }; url: URL }) {
	if (!TABS.includes(params.tab)) redirect(307, `/config/failover-peers/${params.id}/general` + url.search);
}
