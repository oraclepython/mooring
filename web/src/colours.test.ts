import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { expect, it } from 'vitest';

function walk(dir: string): string[] {
	return readdirSync(dir).flatMap((n) => {
		const p = join(dir, n);
		return statSync(p).isDirectory() ? walk(p) : [p];
	});
}

it('no .svelte file holds a hex colour literal; colours live in theme.css', () => {
	const bad = walk('src')
		.filter((f) => f.endsWith('.svelte'))
		.filter((f) => /#[0-9a-fA-F]{3,8}\b/.test(readFileSync(f, 'utf8')));
	expect(bad).toEqual([]);
});

it('theme.css gives links a token colour', () => {
	const css = readFileSync('src/lib/theme.css', 'utf8');
	expect(css).toMatch(/^a\s*\{[^}]*var\(--link\)/m);
	expect(css).toMatch(/a:visited/);
	expect(css).toMatch(/\.problems a/);
});
