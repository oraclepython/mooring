import { redirect } from '@sveltejs/kit';

export function load({ params, url }: { params: { id: string }; url: URL }) {
	redirect(307, `/config/option-defs/${params.id}/general` + url.search);
}
