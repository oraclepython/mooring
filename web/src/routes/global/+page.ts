import { redirect } from '@sveltejs/kit';

// The Global page moved (leg 17b); an old link opens the tab its ?edit= marker names and keeps the whole query.
export function load({ url }: { url: URL }) {
	redirect(307, `/config/global/${url.searchParams.get('edit') === 'statement' ? 'statements' : 'options'}` + url.search);
}
