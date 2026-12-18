import { redirect } from '@sveltejs/kit';

// Moved under its area (leg 17e); old links keep their query.
export function load({ url }: { url: URL }) {
	redirect(307, '/monitoring/notifications' + url.search);
}
