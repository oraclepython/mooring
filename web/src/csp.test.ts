import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';

it('app.html has no inline style (CSP blocks it)', () => {
	const html = readFileSync('src/app.html', 'utf8');
	expect(html).not.toMatch(/\sstyle\s*=/);
	expect(html).not.toMatch(/<style/i);
});

import { readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';

function svelteFiles(dir: string): string[] {
	return readdirSync(dir).flatMap((n) => {
		const p = join(dir, n);
		return statSync(p).isDirectory() ? svelteFiles(p) : p.endsWith('.svelte') ? [p] : [];
	});
}

it('no .svelte file uses a style attribute or style: directive (CSP blocks inline style)', () => {
	for (const f of svelteFiles('src')) {
		const text = readFileSync(f, 'utf8').replace(/<style[\s\S]*?<\/style>/g, '');
		expect(text, f).not.toMatch(/\sstyle\s*[=:]/);
	}
});

it("the announcer style in webui.go is the kit's", () => {
	const svelte = readFileSync('node_modules/@sveltejs/kit/src/runtime/components/root.svelte', 'utf8');
	const el = svelte.match(/<div[^>]*id="svelte-announcer"[^>]*>/);
	const kit = el?.[0].match(/style="([^"]*)"/)?.[1];
	const go = readFileSync('../internal/webui/webui.go', 'utf8').match(/announcerStyle = "([^"]*)"/)?.[1];
	expect(kit).toBeTruthy();
	expect(go).toBe(kit);
});
