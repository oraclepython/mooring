import { redirect } from '@sveltejs/kit';

const TABS = ['options', 'statements', 'blocks', 'other'];

// Any other tab name opens Options; the query string stays.
export function load({ params, url }: { params: { tab: string }; url: URL }) {
	if (!TABS.includes(params.tab)) redirect(307, '/config/global/options' + url.search);
}
