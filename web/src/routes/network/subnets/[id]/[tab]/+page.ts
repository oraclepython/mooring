import { redirect } from '@sveltejs/kit';

const TABS = ['general', 'pools', 'map', 'options', 'statements', 'blocks', 'reservations', 'history'];

// Any other tab name opens General; the query string stays.
export function load({ params, url }: { params: { id: string; tab: string }; url: URL }) {
	if (!TABS.includes(params.tab)) redirect(307, `/network/subnets/${params.id}/general` + url.search);
}
