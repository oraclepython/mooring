import { redirect } from '@sveltejs/kit';

const SECTIONS = ['server', 'leases', 'ddns', 'logging', 'other'];

// Any other section name opens Server behaviour; the query string stays.
export function load({ params, url }: { params: { section: string }; url: URL }) {
	if (!SECTIONS.includes(params.section)) redirect(307, '/settings/dhcp/server' + url.search);
}
