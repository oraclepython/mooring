import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { expect, it } from 'vitest';

function walk(dir: string): string[] {
	return readdirSync(dir).flatMap((n) => {
		const p = join(dir, n);
		return statSync(p).isDirectory() ? walk(p) : [p];
	});
}
const files = walk('src').filter((f) => f.endsWith('.svelte')).map((f) => ({ f, s: readFileSync(f, 'utf8') }));
const css = readFileSync('src/lib/theme.css', 'utf8');
const styleOf = (s: string) => s.match(/<style>([\s\S]*)<\/style>/)?.[1] ?? '';

it('no component styles the shared button classes itself; they live in theme.css', () => {
	const own = /\.(buttons|actions|danger|editrow|rowlist)\b|\.button\b|(^|\s)\.link\b/m;
	expect(files.filter(({ s }) => own.test(styleOf(s))).map(({ f }) => f)).toEqual([]);
	for (const c of ['.buttons', 'button.danger', 'button.link', 'a.button', '.rowlist', '.editrow']) expect(css, c).toContain(c);
});

it('buttons answer to hover, press and keyboard focus', () => {
	for (const s of [':hover', ':active', ':focus-visible']) expect(css, s).toMatch(new RegExp(`button[^{]*${s}`));
});

it('only RowActions draws edit and delete of a row, so they look the same everywhere', () => {
	const others = files.filter(({ f }) => !f.endsWith('RowActions.svelte'));
	expect(others.filter(({ s }) => /Add delete|✎|>Delete…</.test(s)).map(({ f }) => f)).toEqual([]);
});
