import type { components } from './api/schema';

export type Line = components['schemas']['DeploymentDiffLine'];
/** Row is a line shown, or a gap of unchanged lines left out. */
export type Row = Line | { skipped: number };

const changed = (r: Row | undefined): r is Line => !!r && 'op' in r && r.op !== ' ';

/** runs returns the [from, to) of each unbroken run of removed and added rows. */
export function runs(rows: Row[]): [number, number][] {
	const out: [number, number][] = [];
	for (let i = 0; i < rows.length; i++) {
		if (!changed(rows[i])) continue;
		const from = i;
		while (changed(rows[i + 1])) i++;
		out.push([from, i + 1]);
	}
	return out;
}

/** ordered puts the removed lines of each run before the added ones. */
export function ordered(lines: Line[]): Line[] {
	const out = [...lines];
	for (const [from, to] of runs(lines)) {
		const run = lines.slice(from, to);
		out.splice(from, run.length, ...run.filter((l) => l.op === '-'), ...run.filter((l) => l.op === '+'));
	}
	return out;
}

const word = (c: string | undefined) => !!c && /[A-Za-z0-9_-]/.test(c);
const first = (s: string) => s.trimStart().split(/\s/)[0];

/** differing returns the [start, end] of a and of b between their common start and end, widened to whole words. */
function differing(a: string, b: string): [[number, number], [number, number]] {
	const short = Math.min(a.length, b.length);
	let p = 0;
	while (p < short && a[p] === b[p]) p++;
	let s = 0;
	while (s < short - p && a[a.length - 1 - s] === b[b.length - 1 - s]) s++;
	while (p > 0 && word(a[p - 1]) && (word(a[p]) || word(b[p]))) p--;
	while (s > 0 && word(a[a.length - s]) && (word(a[a.length - s - 1]) || word(b[b.length - s - 1]))) s--;
	return [
		[p, a.length - s],
		[p, b.length - s]
	];
}

/** marks gives the part to mark in the lines of a run: the i-th removed and the i-th added line are a pair. */
export function marks(rows: Row[]): Map<Line, [number, number]> {
	const out = new Map<Line, [number, number]>();
	for (const [from, to] of runs(rows)) {
		const run = rows.slice(from, to) as Line[];
		const added = run.filter((l) => l.op === '+');
		run.filter((l) => l.op === '-').forEach((old, i) => {
			const now = added[i];
			if (!now || first(old.text) !== first(now.text)) return;
			const [a, b] = differing(old.text, now.text);
			if (a[1] > a[0]) out.set(old, a);
			if (b[1] > b[0]) out.set(now, b);
		});
	}
	return out;
}

/** folded keeps the lines within ctx of a change and puts a gap in place of each longer stretch; one line is no gap. */
export function folded(lines: Line[], ctx = 3): Row[] {
	const keep = lines.map(() => false);
	lines.forEach((l, i) => {
		if (l.op !== ' ') keep.fill(true, Math.max(0, i - ctx), i + ctx + 1);
	});
	const out: Row[] = [];
	for (let i = 0; i < lines.length; i++) {
		if (keep[i]) {
			out.push(lines[i]);
			continue;
		}
		let end = i;
		while (end < lines.length && !keep[end]) end++;
		out.push(end - i === 1 ? lines[i] : { skipped: end - i });
		i = end - 1;
	}
	return out;
}
