import { redirect } from '@sveltejs/kit';

// The subnet page is tabbed (leg 17b); an old link opens the tab its ?edit= marker names and keeps the whole query.
const tabOf = (url: URL) => {
	const e = url.searchParams.get('edit');
	return e === 'statement' ? 'statements' : e?.startsWith('option:') ? 'options' : 'general';
};

export function load({ params, url }: { params: { id: string }; url: URL }) {
	redirect(307, `/network/subnets/${params.id}/${tabOf(url)}` + url.search);
}
