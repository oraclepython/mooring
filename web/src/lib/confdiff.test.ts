import { describe, expect, it } from 'vitest';
import { folded, marks, ordered, type Line } from './confdiff';

/** lines makes diff lines from strings whose first character is the op. */
const lines = (...s: string[]): Line[] => s.map((l) => ({ op: l[0] as Line['op'], text: l.slice(1) }));
const show = (rows: ReturnType<typeof folded>) => rows.map((r) => ('skipped' in r ? r.skipped : r.op + r.text));
/** marked returns the marked parts of each line, '' for no mark. */
function marked(...s: string[]) {
	const all = lines(...s);
	const m = marks(all);
	return all.map((l) => {
		const r = m.get(l);
		return r ? l.text.slice(r[0], r[1]) : '';
	});
}

it('within a run the removed lines come before the added ones, order kept', () => {
	expect(show(ordered(lines(' a', '+n1', '-o1', '+n2', '-o2', ' b', '+n3', '-o3')))).toEqual([' a', '-o1', '-o2', '+n1', '+n2', ' b', '-o3', '+n3']);
});

describe('marks', () => {
	it('the whole word that differs', () => {
		expect(marked('-  fixed-address 192.168.40.21;', '+  fixed-address 192.168.40.25;')).toEqual(['21', '25']);
	});
	it('a word at the start of the value and at the end of the line', () => {
		expect(marked('-option domain-name "first.example.test";', '+option domain-name "second.example.test";')).toEqual(['first', 'second']);
		expect(marked('-group alpha-one', '+group alpha-two')).toEqual(['alpha-one', 'alpha-two']);
	});
	it('a line longer than its partner', () => {
		expect(marked('-x 5;', '+x 55;')).toEqual(['5', '55']);
		expect(marked('-range a b;', '+range a b extra;')).toEqual(['', ' extra']);
	});
	it('unequal counts leave the lines without a partner unmarked', () => {
		expect(marked('-a 1;', '-a 2;', '+a 3;')).toEqual(['1', '', '3']);
	});
	it('another first word', () => {
		expect(marked('-  host one {', '+  subnet one {')).toEqual(['', '']);
	});
	it('identical apart from spaces: nothing left on one side', () => {
		expect(marked('-a 1;', '+  a 1;')).toEqual(['', '  ']);
	});
	it('runs are paired apart from each other', () => {
		expect(marked('-a 1;', ' x', '+a 2;')).toEqual(['', '', '']);
	});
});

describe('folded', () => {
	const same = (n: number) => Array.from({ length: n }, (_, i) => ' s' + i);
	it('changes at both ends', () => {
		expect(show(folded(lines('-o', ...same(10), '+n')))).toEqual(['-o', ' s0', ' s1', ' s2', 4, ' s7', ' s8', ' s9', '+n']);
	});
	it('long unchanged ends are folded', () => {
		expect(show(folded(lines(...same(5), '+n', ...same(5)), 1))).toEqual([4, ' s4', '+n', ' s0', 4]);
	});
	it('two near changes are joined', () => {
		expect(show(folded(lines('-o', ...same(6), '+n')))).toEqual(['-o', ...same(6), '+n']);
	});
	it('a gap of one line is shown as the line', () => {
		expect(show(folded(lines('-o', ...same(7), '+n')))).toEqual(['-o', ...same(7), '+n']);
	});
	it('no change is one gap', () => {
		expect(show(folded(lines(...same(9))))).toEqual([9]);
	});
});
