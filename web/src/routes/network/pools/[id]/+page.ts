import { redirect } from '@sveltejs/kit';

// The pool page is tabbed (leg 17b).
export function load({ params, url }: { params: { id: string }; url: URL }) {
	redirect(307, `/network/pools/${params.id}/general` + url.search);
}
