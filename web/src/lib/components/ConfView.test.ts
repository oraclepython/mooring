import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it } from 'vitest';
import ConfView from './ConfView.svelte';
import type { Row } from '../confdiff';

const diffRows: Row[] = [
	{ op: ' ', old: 1, new: 1, text: 'subnet one {' },
	{ op: '-', old: 2, text: '  fixed-address 192.168.40.21;' },
	{ op: '+', new: 2, text: '  fixed-address 192.168.40.25;' },
	{ skipped: 12 },
	{ op: '+', new: 15, text: '<img src=x onerror=alert(1)> subnet' }
];
const view = (lines: Row[] = diffRows, diff = true) => render(ConfView, { lines, diff, label: 'The file' });
const win = () => screen.getByRole('region', { name: 'The file' });
const cells = (c: string) => [...win().querySelectorAll('.row:not(.gap)')].map((r) => r.querySelector('.' + c)?.textContent ?? '');
const find = () => screen.getByRole('searchbox', { name: 'Find in file' });
const type = (q: string) => fireEvent.input(find(), { target: { value: q } });
const current = () => win().querySelector('mark.current')?.closest('.row')?.querySelector('.new')?.textContent;

it('a diff has old and new numbers, signs, a gap row and the marked part', () => {
	view();
	expect(win()).toHaveAttribute('tabindex', '0');
	expect(cells('old')).toEqual(['1', '2', '', '']);
	expect(cells('new')).toEqual(['1', '', '2', '15']);
	expect(cells('sign')).toEqual([' ', '-', '+', '+']);
	expect(win()).toHaveTextContent('⋯ 12 unchanged lines');
	expect([...win().querySelectorAll('mark')].map((m) => m.textContent)).toEqual(['21', '25']);
});
it('a plain file has one number column and no sign or change buttons', () => {
	view([{ op: ' ', new: 1, text: 'a;' }], false);
	expect(cells('new')).toEqual(['1']);
	expect(win().querySelector('.old, .sign')).toBeNull();
	expect(screen.queryByRole('button', { name: 'Next change' })).toBeNull();
});
it('HTML in a line stays text', () => {
	view();
	expect(win()).toHaveTextContent('<img src=x onerror=alert(1)> subnet');
	expect(win().querySelector('img')).toBeNull();
});
it('search counts, goes round both ways, and Escape empties it', async () => {
	view();
	await type('SUBNET');
	expect(screen.getByText('1 of 2')).toBeInTheDocument();
	expect(current()).toBe('1');
	await fireEvent.keyDown(find(), { key: 'Enter' });
	expect(screen.getByText('2 of 2')).toBeInTheDocument();
	expect(current()).toBe('15');
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	expect(screen.getByText('1 of 2')).toBeInTheDocument();
	await fireEvent.keyDown(find(), { key: 'Enter', shiftKey: true });
	expect(screen.getByText('2 of 2')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Previous' }));
	expect(screen.getByText('1 of 2')).toBeInTheDocument();
	await fireEvent.keyDown(find(), { key: 'Escape' });
	expect(find()).toHaveValue('');
	expect(screen.queryByText('1 of 2')).toBeNull();
	expect(win().querySelector('mark.hit')).toBeNull();
});
it('a hit across the marked part keeps the text whole', async () => {
	view();
	await type('40.21;');
	expect(screen.getByText('1 of 1')).toBeInTheDocument();
	expect(win()).toHaveTextContent('fixed-address 192.168.40.21;');
	expect([...win().querySelectorAll('mark.hit')].map((m) => m.textContent).join('')).toBe('40.21;');
});
it('no match says so', async () => {
	view();
	await type('nothing-like-it');
	expect(screen.getByText('No match in the lines shown.')).toBeInTheDocument();
});
it('no match in a whole file says so, in a place that was there before', async () => {
	view([{ op: ' ', new: 1, text: 'a;' }], false);
	const count = document.querySelector('.bar [aria-live]');
	expect(count).toHaveTextContent('');
	await type('nothing-like-it');
	expect(count).toHaveTextContent('No match.');
});
it('a letter that grows in lower case does not shift the hit', async () => {
	view([{ op: ' ', new: 1, text: '# İİ host nas' }], false);
	await type('NAS');
	expect(win().querySelector('mark.hit')).toHaveTextContent('nas');
});
it('the change buttons go from run to run and round', async () => {
	view();
	const at = () => win().querySelector('.row.at .new, .row.at .old')?.closest('.row')?.textContent;
	expect(screen.getByText('0 of 2 changes')).toBeInTheDocument();
	const next = screen.getByRole('button', { name: 'Next change' });
	await fireEvent.click(next);
	expect(screen.getByText('1 of 2 changes')).toBeInTheDocument();
	expect(at()).toContain('40.21');
	await fireEvent.click(next);
	expect(screen.getByText('2 of 2 changes')).toBeInTheDocument();
	expect(at()).toContain('onerror');
	await fireEvent.click(next);
	expect(screen.getByText('1 of 2 changes')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Previous change' }));
	expect(screen.getByText('2 of 2 changes')).toBeInTheDocument();
});
