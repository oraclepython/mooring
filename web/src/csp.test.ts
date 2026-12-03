import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';

it('app.html has no inline style (CSP blocks it)', () => {
	const html = readFileSync('src/app.html', 'utf8');
	expect(html).not.toMatch(/\sstyle\s*=/);
	expect(html).not.toMatch(/<style/i);
});
