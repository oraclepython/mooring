import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
import type { Problem } from '../api/client';
import type { components } from '../api/schema';
import { emptyBlock, fromBlock, type BlockKind } from '../blockform';
import { reactive } from '../testing-state.svelte';
import BlockForm from './BlockForm.svelte';

type Block = components['schemas']['Block'];
const NID = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
const t = (text: string) => ({ text });
const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const type = (label: string, value: string) => fireEvent.input(screen.getByLabelText(label), { target: { value } });
const pick = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const applier = (answer: Problem | null = null) => vi.fn(async (_: Record<string, unknown>) => answer);
const form = (extra: Record<string, unknown> = {}) => render(BlockForm, { initial: emptyBlock('if'), oncancel: () => {}, apply: applier(), ...extra });
const err = (path: string, message: string) => ({ path, code: 'c', message });
const bad = (...errors: ReturnType<typeof err>[]): Problem => ({ status: 422, title: 'Invalid', errors });
const apply = () => screen.getByRole('button', { name: 'Apply to draft' });

it('a new if with an else sends what was typed', async () => {
	const fn = applier();
	form({ apply: fn, kinds: true });
	await type('Condition', 'known');
	await type('Body line 1', 'deny booting;');
	await click('+ else');
	expect(screen.queryByRole('button', { name: '+ else' })).toBeNull();
	await click('+ elsif');
	await type('elsif 1 condition', 'x');
	await type('elsif 1 line 1', 'a;');
	await type('else line 1', 'b;');
	expect([...document.querySelectorAll('legend')].map((l) => l.textContent)).toEqual(['elsif', 'else']);
	await click('Apply to draft');
	expect(fn).toHaveBeenCalledWith({ kind: 'if', expr: t('known'), body: [t('deny booting;')], elsifs: [{ expr: t('x'), body: [t('a;')] }], else: { body: [t('b;')] } });
});

it('a new switch, on and define', async () => {
	const fn = applier();
	form({ apply: fn, kinds: true });
	await type('Condition', 'option x');
	await pick('Block kind', 'switch');
	expect(screen.getByLabelText('Expression')).toHaveValue('option x');
	expect(screen.queryByLabelText('Body line 1')).toBeNull();
	await click('+ default');
	await click('+ case');
	await click('+ case');
	await type('case 1 value', '"a"');
	await type('case 2 value', '"b"');
	await click('Move default down');
	await click('Remove case 2 line 1');
	await type('case 1 line 1', 'x;');
	await type('default line 1', 'd;');
	await click('Apply to draft');
	expect(fn).toHaveBeenLastCalledWith({ kind: 'switch', expr: t('option x'), cases: [{ value: t('"a"'), body: [t('x;')] }, { value: t('"b"'), body: [] }], default: { body: [t('d;')] }, default_at: 1 });

	await pick('Block kind', 'on');
	await fireEvent.click(screen.getByLabelText('expiry'));
	await fireEvent.click(screen.getByLabelText('release'));
	await fireEvent.click(screen.getByLabelText('commit'));
	await fireEvent.click(screen.getByLabelText('release'));
	await type('Body line 1', 'log(info, "x");');
	await click('Apply to draft');
	expect(fn).toHaveBeenLastCalledWith({ kind: 'on', events: ['expiry', 'commit'], body: [t('log(info, "x");')] });

	await pick('Block kind', 'define');
	expect(screen.getByLabelText('Body line 1')).toHaveValue('log(info, "x");');
	await type('Function name', 'f');
	await type('Parameters', 'a, b');
	await click('Apply to draft');
	expect(fn).toHaveBeenLastCalledWith({ kind: 'define', name: 'f', params: ['a', 'b'], body: [t('log(info, "x");')] });
});

it('the branch of a new nested block is sent', async () => {
	const fn = applier();
	form({ apply: fn, branches: [{ value: '', label: 'if' }, { value: 'else', label: 'else' }] });
	await pick('Branch', 'else');
	await click('Apply to draft');
	expect(fn.mock.calls[0][0]).toMatchObject({ branch: 'else' });
});

const ifBlock: Block = { kind: 'if', expr_text: 'known', body: [t('a;'), { block: NID, kind: 'if' }], elsifs: [{ expr_text: 'x', body: [t('b;')] }], else: { body: [t('c;')] } };
const edit = (extra: Record<string, unknown> = {}) => form({ initial: fromBlock(ifBlock), was: fromBlock(ifBlock), ...extra });

it('an edit sends only what changed; without a change Apply is off', async () => {
	const fn = applier();
	edit({ apply: fn });
	expect(apply()).toBeDisabled();
	expect(screen.queryByLabelText('Block kind')).toBeNull();
	await type('Condition', 'unknown');
	expect(apply()).toBeEnabled();
	await click('Apply to draft');
	expect(fn).toHaveBeenCalledWith({ expr: t('unknown') });
	await type('Condition', 'known');
	expect(apply()).toBeDisabled();
});

it('an error shows at its field: condition, line of an elsif, case value', async () => {
	edit({ apply: applier(bad(err('expr.text', 'bad condition'), err('elsifs[0].body[0].text', 'bad line'))) });
	await type('Condition', 'unknown');
	await click('Apply to draft');
	expect(screen.getByLabelText('Condition')).toHaveAttribute('aria-invalid', 'true');
	expect(screen.getByLabelText('elsif 1 line 1')).toHaveAttribute('aria-invalid', 'true');
	expect(screen.getByLabelText('elsif 1 condition')).not.toHaveAttribute('aria-invalid');
	expect(screen.getAllByRole('alert').map((a) => a.textContent)).toEqual(['bad condition', 'bad line']);
});

it('an error of a case value shows at it', async () => {
	const fn = applier(bad(err('cases[0].value', 'bad value')));
	form({ apply: fn, initial: emptyBlock('switch') });
	await click('+ case');
	await click('Apply to draft');
	expect(screen.getByLabelText('case 1 value')).toHaveAttribute('aria-invalid', 'true');
	expect(screen.getByRole('alert')).toHaveTextContent('bad value');
});

it('an error without a field shows above the buttons', async () => {
	form({ apply: applier(bad(err('parent', 'no such parent'), err('expr', 'bad condition'))) });
	await click('Apply to draft');
	const list = screen.getAllByRole('alert').find((a) => a.classList.contains('problems'))!;
	expect(within(list).getByText(/no such parent/)).toBeInTheDocument();
	expect(within(list).queryByText(/bad condition/)).toBeNull();
	expect(list.compareDocumentPosition(apply()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

it('adding a line drops the old errors', async () => {
	form({ apply: applier(bad(err('body[0]', 'bad line'))) });
	await click('Apply to draft');
	expect(screen.getByRole('alert')).toHaveTextContent('bad line');
	await click('Add line to Body');
	expect(screen.queryByRole('alert')).toBeNull();
	expect(screen.getByLabelText('Body line 2')).toHaveValue('');
});

it('a nested block can be moved but not removed or typed over', async () => {
	const fn = applier();
	edit({ apply: fn });
	expect(screen.queryByLabelText('Body line 2')).toBeNull();
	expect(screen.queryByRole('button', { name: 'Remove Body line 2' })).toBeNull();
	expect(screen.getByText('nested if block')).toBeInTheDocument();
	expect(screen.getByText(NID)).toBeInTheDocument();
	await click('Move Body line 2 up');
	await click('Apply to draft');
	expect(fn).toHaveBeenCalledWith({ body: [{ block: NID }, t('a;')] });
});

it('a refused apply keeps what was typed', async () => {
	form({ apply: applier(bad(err('expr', 'no'))) });
	await type('Condition', 'typed');
	await click('Apply to draft');
	expect(screen.getByLabelText('Condition')).toHaveValue('typed');
	expect(apply()).toBeEnabled();
});

it('412 offers Reload', async () => {
	const onreload = vi.fn();
	form({ apply: applier({ status: 412, title: 'Precondition failed' }), onreload });
	await click('Apply to draft');
	expect(screen.getByText('The draft changed since this block was read')).toBeInTheDocument();
	await click('Reload (drops what you typed)');
	expect(onreload).toHaveBeenCalled();
});

it('Cancel cancels, and without apply there is no Apply', async () => {
	const oncancel = vi.fn();
	render(BlockForm, { initial: emptyBlock('if' as BlockKind), oncancel });
	expect(screen.queryByRole('button', { name: 'Apply to draft' })).toBeNull();
	await click('Cancel');
	expect(oncancel).toHaveBeenCalled();
});

it('the block as read is not changed by typing', async () => {
	const initial = reactive(fromBlock(ifBlock));
	const was = reactive(fromBlock(ifBlock));
	const before = JSON.stringify([initial, was]);
	form({ initial, was });
	await type('Condition', 'z');
	await type('Body line 1', 'z;');
	await click('Move Body line 2 up');
	await click('Remove elsif 1');
	expect(JSON.stringify([initial, was])).toBe(before);
});

it('kind, branch and arms have visible labels and an arm has its controls at its head', async () => {
	form({ kinds: true, branches: [{ value: '', label: 'if' }] });
	expect(screen.getByText('Kind')).toBeVisible();
	expect(screen.getByText('Goes into')).toBeVisible();
	await click('+ elsif');
	await click('+ else');
	const [elsif, other] = [...document.querySelectorAll('fieldset[data-arm]')] as HTMLElement[];
	expect(within(elsif).getByText('Condition')).toBeVisible();
	expect([...elsif.querySelectorAll('input, button')].map((e) => e.getAttribute('aria-label')).slice(0, 4)).toEqual(['elsif 1 condition', 'Move elsif 1 up', 'Move elsif 1 down', 'Remove elsif 1']);
	for (const t of ['Move up', 'Move down', 'Remove elsif']) expect(within(elsif).getByText(t)).toBeVisible();
	expect(other.querySelector('input, button')).toHaveAccessibleName('Remove else');
	expect(within(other).getByText('Remove else')).toBeVisible();
	await click('Cancel');
});

it('the value of a case is labelled Value', async () => {
	form({ kinds: true });
	await pick('Block kind', 'switch');
	await click('+ case');
	expect(within(document.querySelector('fieldset[data-arm]') as HTMLElement).getByText('Value')).toBeVisible();
});

const focused = (name: string) => waitFor(() => expect(screen.getByRole('button', { name })).toHaveFocus());

it('after removing a branch the focus goes to the Remove of the arm now there, else of the last, else to + elsif', async () => {
	form();
	await click('+ elsif');
	await click('+ elsif');
	await click('+ elsif');
	await type('elsif 3 condition', 'third');
	await click('Remove elsif 2');
	await focused('Remove elsif 2');
	expect(screen.getByLabelText('elsif 2 condition')).toHaveValue('third');
	await click('Remove elsif 2');
	await focused('Remove elsif 1');
	await click('Remove elsif 1');
	await focused('+ elsif');
});

it('after removing the only case the focus goes to + case', async () => {
	form({ initial: emptyBlock('switch') });
	await click('+ case');
	await click('Remove case 1');
	await focused('+ case');
});

// An apply whose answer the test gives, after it has changed the form.
const held = () => {
	const answers: ((p: Problem) => void)[] = [];
	return { apply: () => new Promise<Problem>((r) => answers.push(r)), answer: (p: Problem) => answers.at(-1)!(p) };
};

it('a refusal that arrives after lines were moved stands at no line; the next request places it again', async () => {
	const h = held();
	form({ apply: h.apply });
	await click('Add line to Body');
	await click('Apply to draft');
	await click('Move Body line 2 up');
	h.answer(bad(err('body[0]', 'bad line'), err('expr', 'bad condition')));
	const list = await screen.findByRole('alert');
	expect(list).toHaveClass('problems');
	expect(list).toHaveTextContent('body[0]:bad line');
	expect(list).toHaveTextContent('expr:bad condition');
	for (const l of ['Condition', 'Body line 1', 'Body line 2']) expect(screen.getByLabelText(l)).not.toHaveAttribute('aria-invalid');

	await waitFor(() => expect(apply()).toBeEnabled());
	await click('Apply to draft');
	h.answer(bad(err('body[0]', 'bad line')));
	await waitFor(() => expect(screen.getByLabelText('Body line 1')).toHaveAttribute('aria-invalid', 'true'));
	expect(screen.getByRole('alert')).not.toHaveClass('problems');
});

it('typing while the answer is awaited leaves the refusal at its line', async () => {
	const h = held();
	form({ apply: h.apply });
	await click('Apply to draft');
	await type('Body line 1', 'typed;');
	h.answer(bad(err('body[0]', 'bad line')));
	await waitFor(() => expect(screen.getByLabelText('Body line 1')).toHaveAttribute('aria-invalid', 'true'));
});
