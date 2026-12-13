import { redirect } from '@sveltejs/kit';

// The reservation page is tabbed (leg 17b); an old link opens the tab its ?edit= marker names and keeps the whole query.
export function load({ params, url }: { params: { id: string }; url: URL }) {
	const e = url.searchParams.get('edit');
	const tab = e === 'statement' ? 'statements' : e?.startsWith('option:') ? 'options' : 'general';
	redirect(307, `/network/reservations/${params.id}/${tab}` + url.search);
}
