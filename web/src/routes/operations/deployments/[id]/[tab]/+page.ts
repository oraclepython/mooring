import { redirect } from '@sveltejs/kit';

const TABS = ['details', 'changes', 'file'];

// Any other tab name opens Details; the query string stays.
export function load({ params, url }: { params: { id: string; tab: string }; url: URL }) {
	if (!TABS.includes(params.tab)) redirect(307, `/operations/deployments/${params.id}/details` + url.search);
}
