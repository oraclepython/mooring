import { redirect } from '@sveltejs/kit';

export function load({ params, url }: { params: { id: string }; url: URL }) {
	redirect(307, `/config/keys/${params.id}/general` + url.search);
}
